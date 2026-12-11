package netlink

import (
	"errors"

	"github.com/vishvananda/netlink/nl"
	"golang.org/x/sys/unix"
)

// WireguardDeviceByName sends WG_CMD_GET_DEVICE for a named interface and
// returns the raw response message payloads (each starting with the Genlmsg
// header).
func (h *Handle) WireguardDeviceByName(name string) ([][]byte, error) {
	f, err := h.GenlFamilyGet(nl.GENL_WG_NAME)
	if err != nil {
		return nil, err
	}
	msg := &nl.Genlmsg{
		Command: nl.WG_CMD_GET_DEVICE,
		Version: nl.GENL_WG_VERSION,
	}
	req := h.newNetlinkRequest(int(f.ID), unix.NLM_F_DUMP)
	req.AddData(msg)
	req.AddData(nl.NewRtAttr(nl.WGDEVICE_A_IFNAME, nl.ZeroTerminated(name)))
	return req.Execute(unix.NETLINK_GENERIC, 0)
}

// WireguardDevices sends WG_CMD_GET_DEVICE with NLM_F_DUMP and returns the
// raw response message payloads.
// If the returned error is [ErrDumpInterrupted], results may be inconsistent
// or incomplete.
func (h *Handle) WireguardDevices() ([][]byte, error) {
	f, err := h.GenlFamilyGet(nl.GENL_WG_NAME)
	if err != nil {
		return nil, err
	}
	msg := &nl.Genlmsg{
		Command: nl.WG_CMD_GET_DEVICE,
		Version: nl.GENL_WG_VERSION,
	}
	req := h.newNetlinkRequest(int(f.ID), unix.NLM_F_DUMP)
	req.AddData(msg)
	msgs, executeErr := req.Execute(unix.NETLINK_GENERIC, 0)
	if executeErr != nil && !errors.Is(executeErr, ErrDumpInterrupted) {
		return nil, executeErr
	}
	return msgs, executeErr
}

// WireguardConfigureDevice sends WG_CMD_SET_DEVICE with the provided
// pre-serialized attribute bytes.
func (h *Handle) WireguardConfigureDevice(name string, attrb []byte) error {
	f, err := h.GenlFamilyGet(nl.GENL_WG_NAME)
	if err != nil {
		return err
	}
	msg := &nl.Genlmsg{
		Command: nl.WG_CMD_SET_DEVICE,
		Version: nl.GENL_WG_VERSION,
	}
	req := h.newNetlinkRequest(int(f.ID), unix.NLM_F_ACK)
	req.AddData(msg)
	req.RawData = attrb
	_, err = req.Execute(unix.NETLINK_GENERIC, 0)
	return err
}

// WireguardLinkNames returns the interface names of all WireGuard links.
func (h *Handle) WireguardLinkNames() ([]string, error) {
	links, err := h.LinkList()
	if err != nil {
		return nil, err
	}
	var names []string
	for _, link := range links {
		if link.Type() == "wireguard" {
			names = append(names, link.Attrs().Name)
		}
	}
	return names, nil
}
