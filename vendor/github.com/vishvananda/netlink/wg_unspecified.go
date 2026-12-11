//go:build !linux
// +build !linux

package netlink

func (h *Handle) WireguardDeviceByName(name string) ([][]byte, error) {
	return nil, ErrNotImplemented
}

func (h *Handle) WireguardDevices() ([][]byte, error) {
	return nil, ErrNotImplemented
}

func (h *Handle) WireguardConfigureDevice(name string, attrb []byte) error {
	return ErrNotImplemented
}

func (h *Handle) WireguardLinkNames() ([]string, error) {
	return nil, ErrNotImplemented
}
