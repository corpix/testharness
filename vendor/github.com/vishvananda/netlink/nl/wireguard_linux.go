package nl

import "time"

// WireGuard generic netlink family constants.
const (
	GENL_WG_NAME    = "wireguard"
	GENL_WG_VERSION = 1
)

// WireGuard multicast group names.
const (
	GENL_WG_MCGRP_AUTH = "auth"
)

// WireGuard commands.
const (
	WG_CMD_GET_DEVICE   uint8 = 0
	WG_CMD_SET_DEVICE   uint8 = 1
	WG_CMD_UNKNOWN_PEER uint8 = 2
	WG_CMD_MAX          uint8 = 2
)

// WireGuard device attribute IDs.
const (
	WGDEVICE_F_REPLACE_PEERS = 0x1
	WGDEVICE_A_UNSPEC        = 0x0
	WGDEVICE_A_IFINDEX       = 0x1
	WGDEVICE_A_IFNAME        = 0x2
	WGDEVICE_A_PRIVATE_KEY   = 0x3
	WGDEVICE_A_PUBLIC_KEY    = 0x4
	WGDEVICE_A_FLAGS         = 0x5
	WGDEVICE_A_LISTEN_PORT   = 0x6
	WGDEVICE_A_FWMARK        = 0x7
	WGDEVICE_A_PEERS         = 0x8

	// AmneziaWG extensions.
	WGDEVICE_A_JC   = 0x9
	WGDEVICE_A_JMIN = 0xa
	WGDEVICE_A_JMAX = 0xb
	WGDEVICE_A_S1   = 0xc
	WGDEVICE_A_S2   = 0xd
	WGDEVICE_A_H1   = 0xe
	WGDEVICE_A_H2   = 0xf
	WGDEVICE_A_H3   = 0x10
	WGDEVICE_A_H4   = 0x11
	WGDEVICE_A_PEER = 0x12
	WGDEVICE_A_S3   = 0x13
	WGDEVICE_A_S4   = 0x14
	WGDEVICE_A_I1   = 0x15
	WGDEVICE_A_I2   = 0x16
	WGDEVICE_A_I3   = 0x17
	WGDEVICE_A_I4   = 0x18
	WGDEVICE_A_I5   = 0x19

	// AmneziaWG 3 extensions.
	WGDEVICE_A_HEADER_PROTECTION_KEY    = 0x1a
	WGDEVICE_A_CONTENT_PADDING_ADDITION = 0x1b
	WGDEVICE_A_REKEY_AFTER_TIME         = 0x1c
	WGDEVICE_A_REKEY_TIMEOUT            = 0x1d
	WGDEVICE_A_REJECT_AFTER_TIME        = 0x1e
	WGDEVICE_A_KEEPALIVE_TIMEOUT        = 0x1f
	WGDEVICE_A_MAX_HANDSHAKE_ATTEMPTS   = 0x20
	WGDEVICE_A_RANDOM_TRAILERS          = 0x21
	WGDEVICE_A_DISABLE_COOKIES          = 0x22

	// Attributes from 0x40 up are local extensions; everything below is
	// reserved for AmneziaWG upstream.
	WGDEVICE_A_CREATING_NET = 0x40
	WGDEVICE_A_MAX          = 0x40
)

// WireGuard peer flags and attribute IDs.
const (
	WGPEER_F_REMOVE_ME                     = 0x1
	WGPEER_F_REPLACE_ALLOWEDIPS            = 0x2
	WGPEER_F_UPDATE_ONLY                   = 0x4
	WGPEER_A_UNSPEC                        = 0x0
	WGPEER_A_PUBLIC_KEY                    = 0x1
	WGPEER_A_PRESHARED_KEY                 = 0x2
	WGPEER_A_FLAGS                         = 0x3
	WGPEER_A_ENDPOINT                      = 0x4
	WGPEER_A_PERSISTENT_KEEPALIVE_INTERVAL = 0x5
	WGPEER_A_LAST_HANDSHAKE_TIME           = 0x6
	WGPEER_A_RX_BYTES                      = 0x7
	WGPEER_A_TX_BYTES                      = 0x8
	WGPEER_A_ALLOWEDIPS                    = 0x9
	WGPEER_A_PROTOCOL_VERSION              = 0xa

	// Attributes from 0x40 up are local extensions; everything below is
	// reserved for AmneziaWG upstream. 0xb was WGPEER_A_ADVANCED_SECURITY.
	WGPEER_A_RX_INNER_BYTES = 0x40
	WGPEER_A_TX_INNER_BYTES = 0x41
	WGPEER_A_RX_PACKETS     = 0x42
	WGPEER_A_TX_PACKETS     = 0x43
	WGPEER_A_MAX            = 0x43
)

// WireGuard allowed-IP attribute IDs.
const (
	WGALLOWEDIP_A_UNSPEC    = 0x0
	WGALLOWEDIP_A_FAMILY    = 0x1
	WGALLOWEDIP_A_IPADDR    = 0x2
	WGALLOWEDIP_A_CIDR_MASK = 0x3
	WGALLOWEDIP_A_MAX       = 0x3
)

// WireGuard timing constants from wireguard/messages.h.
const (
	// WGREKEY_TIMEOUT is the retransmission interval for incomplete handshakes.
	WGREKEY_TIMEOUT = time.Second * 5
	// WGKEEPALIVE_TIMEOUT is the keepalive interval.
	WGKEEPALIVE_TIMEOUT = time.Second * 10
	// WGEXPIRED_NEW_HANDSHAKE is when a new handshake is initiated after silence.
	WGEXPIRED_NEW_HANDSHAKE = WGREKEY_TIMEOUT + WGKEEPALIVE_TIMEOUT
	// WGREKEY_AFTER_TIME is the key lifetime before rekeying.
	WGREKEY_AFTER_TIME = time.Second * 120
)
