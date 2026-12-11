package net

import (
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"git.tatikoma.dev/corpix/atlas/errors"
)

const (
	ethtoolCmdSfeatures = 0x0000003b
	ethtoolCmdGfeatures = 0x0000003a
	ethtoolCmdGstrings  = 0x0000001b
	ethtoolCmdGssetInfo = 0x00000037
	ethSsFeatures       = 4
	ethGstringLen       = 32
	ethFeatureBlockBits = 32
	siocEthtool         = 0x8946

	EthtoolFeatureTxTcpSegmentation         = "tx-tcp-segmentation"
	EthtoolFeatureTxTcp6Segmentation        = "tx-tcp6-segmentation"
	EthtoolFeatureTxTcpEcnSegmentation      = "tx-tcp-ecn-segmentation"
	EthtoolFeatureTxTcpMangleIdSegmentation = "tx-tcp-mangleid-segmentation"
	EthtoolFeatureTxGenericSegmentation     = "tx-generic-segmentation"
)

// EthtoolOffloadingFeaturesRegistry contains ethtool feature names used for toggling
// software offloading/segmentation (TSO/GSO) via ETHTOOL_SFEATURES.
var EthtoolOffloadingFeaturesRegistry = map[string]void{
	EthtoolFeatureTxTcpSegmentation:         {},
	EthtoolFeatureTxTcp6Segmentation:        {},
	EthtoolFeatureTxTcpEcnSegmentation:      {},
	EthtoolFeatureTxTcpMangleIdSegmentation: {},
	EthtoolFeatureTxGenericSegmentation:     {},
}

type (
	Ifreq struct {
		name [unix.IFNAMSIZ]byte
		data uintptr
	}

	ethtoolSsetInfo struct {
		cmd      uint32
		reserved uint32
		mask     uint64
		data     [1]uint32
	}

	ethtoolGstrings struct {
		cmd       uint32
		stringSet uint32
		len       uint32
	}

	ethtoolSetFeaturesBlock struct {
		valid     uint32
		requested uint32
	}

	ethtoolSfeatures struct {
		cmd  uint32
		size uint32
	}

	ethtoolGetFeaturesBlock struct {
		available    uint32
		requested    uint32
		active       uint32
		neverChanged uint32
	}

	ethtoolGfeatures struct {
		cmd  uint32
		size uint32
	}

	// EthtoolSfeatures wraps the ETHTOOL_SFEATURES request buffer.
	EthtoolSfeatures struct {
		buf []byte
	}

	// EthtoolClient provides a small wrapper around the ETHTOOL_* ioctl interface.
	// It exposes both high-level helpers (SetOffloading) and low-level building
	// blocks (FeatureNames/FeatureIndexes/BuildFeatureBlocks) for callers that need
	// custom feature manipulation.
	EthtoolClient struct {
		linkName string
		fd       int
	}
)

func (c *EthtoolClient) Close() error {
	if err := unix.Close(c.fd); err != nil {
		return errors.Wrap(err, "failed to close ethtool socket")
	}
	return nil
}

// NewIfreq builds a raw ifreq for the client link name.
func (c *EthtoolClient) NewIfreq(data unsafe.Pointer) *Ifreq {
	req := &Ifreq{data: uintptr(data)}
	copy(req.name[:unix.IFNAMSIZ-1], c.linkName)
	return req
}

// Request builds an ioctl request for the client link name.
func (c *EthtoolClient) Request(data unsafe.Pointer) *Ifreq {
	return c.NewIfreq(data)
}

func (c *EthtoolClient) Ioctl(req *Ifreq) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(c.fd), siocEthtool, uintptr(unsafe.Pointer(req)))
	if errno != 0 {
		return errno
	}
	return nil
}

func (c *EthtoolClient) SetOffloading(enabled bool) error {
	featureNames, err := c.FeatureNames()
	if err != nil {
		return err
	}

	if len(featureNames) == 0 {
		return nil
	}

	targets := c.FeatureIndexes(featureNames, EthtoolOffloadingFeaturesRegistry)
	if len(targets) == 0 {
		return nil
	}

	sfeatures, err := c.BuildFeatureBlocks(featureNames, targets, enabled)
	if err != nil {
		return err
	}

	ifreq := c.Request(sfeatures.Ptr())

	err = c.Ioctl(ifreq)
	if err != nil {
		return errors.Wrapf(err, "failed to set offloading features for %q", c.linkName)
	}
	return nil
}

func (c *EthtoolClient) OffloadingDisabled() (bool, error) {
	featureNames, err := c.FeatureNames()
	if err != nil {
		return false, err
	}
	if len(featureNames) == 0 {
		return true, nil
	}

	targets := c.FeatureIndexes(featureNames, EthtoolOffloadingFeaturesRegistry)
	if len(targets) == 0 {
		return true, nil
	}

	blockCount := (len(featureNames) + ethFeatureBlockBits - 1) / ethFeatureBlockBits
	featuresSize := int(unsafe.Sizeof(ethtoolGfeatures{})) + blockCount*int(unsafe.Sizeof(ethtoolGetFeaturesBlock{}))
	buf := make([]byte, featuresSize)
	gfeatures := (*ethtoolGfeatures)(unsafe.Pointer(&buf[0]))
	gfeatures.cmd = ethtoolCmdGfeatures
	gfeatures.size = uint32(blockCount)

	ifreq := c.Request(unsafe.Pointer(gfeatures))
	err = c.Ioctl(ifreq)
	if err != nil {
		if err == unix.EOPNOTSUPP {
			return true, nil
		}
		return false, errors.Wrapf(err, "failed to get offloading features for %q", c.linkName)
	}

	// gfeatures is a variable-length header; the blocks array starts right after it.
	blocksPtr := unsafe.Pointer(uintptr(unsafe.Pointer(gfeatures)) + unsafe.Sizeof(*gfeatures))
	blocks := unsafe.Slice((*ethtoolGetFeaturesBlock)(blocksPtr), blockCount)
	availableTargets := 0
	for _, idx := range targets {
		block := idx / ethFeatureBlockBits
		bit := uint(idx % ethFeatureBlockBits)
		if blocks[block].available&(1<<bit) == 0 {
			continue
		}
		availableTargets++
		if blocks[block].active&(1<<bit) != 0 {
			return false, nil
		}
	}

	if availableTargets == 0 {
		return true, nil
	}
	return true, nil
}

// BuildFeatureBlocks constructs an ETHTOOL_SFEATURES request using selected
// feature bit positions from FeatureIndexes.
func (c *EthtoolClient) BuildFeatureBlocks(
	featureNames []string,
	targets []int,
	enabled bool,
) (*EthtoolSfeatures, error) {
	if len(targets) == 0 {
		return nil, errors.Errorf("no offloading targets found for %q", c.linkName)
	}

	blockCount := (len(featureNames) + ethFeatureBlockBits - 1) / ethFeatureBlockBits
	sfeaturesSize := int(unsafe.Sizeof(ethtoolSfeatures{})) + blockCount*int(unsafe.Sizeof(ethtoolSetFeaturesBlock{}))
	buf := make([]byte, sfeaturesSize)
	sfeatures := (*ethtoolSfeatures)(unsafe.Pointer(&buf[0]))
	sfeatures.cmd = ethtoolCmdSfeatures
	sfeatures.size = uint32(blockCount)
	blocks := (*[1 << 30]ethtoolSetFeaturesBlock)(unsafe.Pointer(uintptr(unsafe.Pointer(sfeatures)) + unsafe.Sizeof(*sfeatures)))[:blockCount:blockCount]

	for _, idx := range targets {
		block := idx / ethFeatureBlockBits
		bit := uint(idx % ethFeatureBlockBits)
		blocks[block].valid |= 1 << bit
		if enabled {
			blocks[block].requested |= 1 << bit
		}
	}

	return &EthtoolSfeatures{buf: buf}, nil
}

// Ptr returns a pointer to the underlying ETHTOOL_SFEATURES buffer.
func (s *EthtoolSfeatures) Ptr() unsafe.Pointer {
	return unsafe.Pointer(&s.buf[0])
}

// FeatureNames returns the ethtool feature names in the order expected by
// ETHTOOL_SFEATURES; each feature is a named capability flag exposed by the
// NIC/driver (for example, TCP segmentation offload), and its position maps
// to the bit index used by FeatureIndexes.
func (c *EthtoolClient) FeatureNames() ([]string, error) {
	info := &ethtoolSsetInfo{
		cmd:  ethtoolCmdGssetInfo,
		mask: 1 << ethSsFeatures,
	}

	ifreq := c.Request(unsafe.Pointer(info))

	err := c.Ioctl(ifreq)
	if err != nil {
		if err == unix.EOPNOTSUPP {
			return nil, nil
		}
		return nil, errors.Wrapf(err, "failed to get ethtool feature set info for %q", c.linkName)
	}

	if info.mask&(1<<ethSsFeatures) == 0 {
		return nil, nil
	}

	count := int(info.data[0])
	if count == 0 {
		return nil, nil
	}

	gstringsSize := int(unsafe.Sizeof(ethtoolGstrings{})) + count*ethGstringLen
	buf := make([]byte, gstringsSize)
	gstrings := (*ethtoolGstrings)(unsafe.Pointer(&buf[0]))
	gstrings.cmd = ethtoolCmdGstrings
	gstrings.stringSet = ethSsFeatures
	gstrings.len = uint32(count)

	ifreq.data = uintptr(unsafe.Pointer(gstrings))

	err = c.Ioctl(ifreq)
	if err != nil {
		if err == unix.EOPNOTSUPP {
			return nil, nil
		}
		return nil, errors.Wrapf(err, "failed to get ethtool feature names for %q", c.linkName)
	}

	dataOffset := int(unsafe.Sizeof(*gstrings))
	data := buf[dataOffset:]
	names := make([]string, 0, count)
	for i := range count {
		start := i * ethGstringLen
		end := start + ethGstringLen
		if end > len(data) {
			break
		}
		name := strings.TrimRight(string(data[start:end]), "\x00")
		if name != "" {
			names = append(names, name)
		} else {
			names = append(names, "")
		}
	}
	return names, nil
}

// FeatureIndexes maps feature names from FeatureNames to their bit positions in
// the ETHTOOL_SFEATURES bitmap, so callers can build valid feature blocks.
func (c *EthtoolClient) FeatureIndexes(
	names []string,
	registry map[string]void,
) []int {
	var indexes []int
	for idx, name := range names {
		if _, ok := registry[name]; ok {
			indexes = append(indexes, idx)
		}
	}
	return indexes
}

func NewEthtoolClient(linkName string) (*EthtoolClient, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, errors.Wrap(err, "failed to open ethtool socket")
	}
	return &EthtoolClient{
		fd:       fd,
		linkName: linkName,
	}, nil
}

func SetLinkOffloading(linkName string, enabled bool) error {
	client, err := NewEthtoolClient(linkName)
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()

	return client.SetOffloading(enabled)
}

func GetLinkOffloadingDisabled(linkName string) (bool, error) {
	client, err := NewEthtoolClient(linkName)
	if err != nil {
		return false, err
	}
	defer func() { _ = client.Close() }()

	return client.OffloadingDisabled()
}
