package main

import (
	"encoding/binary"
	"strings"
)

// UDP has no handshake, so an open port only shows itself if the service
// answers. Most services ignore junk, so well-known ports get a valid request.
// A port with several probes alternates between them on each attempt.

// genericProbe is sent to every port without a specific probe.
var genericProbe = [][]byte{[]byte("x")}

var udpProbes = map[int][][]byte{
	53:    {dnsQuery("", 2)},                              // NS query for "."
	111:   {rpcNull(100000, 2)},                           // rpcbind NULL call
	123:   {ntpRequest()},                                 // NTPv4 client request
	137:   {netbiosStatus()},                              // NBSTAT node status
	161:   {snmpV3Discovery(), snmpV1Public()},            // v3 needs no community
	443:   {quicVersionNegotiation()},                     // HTTP/3
	1194:  {openVPNReset()},                               // only without tls-auth/tls-crypt
	1900:  {ssdpSearch()},                                 // UPnP discovery
	3478:  {stunBinding()},                                // STUN binding request
	5353:  {dnsQuery("_services._dns-sd._udp.local", 12)}, // mDNS service list (PTR)
	8443:  {quicVersionNegotiation()},
	19302: {stunBinding()},
}

func probesFor(port int) [][]byte {
	if p, ok := udpProbes[port]; ok {
		return p
	}
	return genericProbe
}

// dnsQuery builds a one-question DNS query with recursion desired.
func dnsQuery(name string, qtype uint16) []byte {
	b := []byte{0x12, 0x34, 0x01, 0x00, 0, 1, 0, 0, 0, 0, 0, 0}
	if name != "" {
		for _, label := range strings.Split(name, ".") {
			b = append(b, byte(len(label)))
			b = append(b, label...)
		}
	}
	b = append(b, 0)
	b = binary.BigEndian.AppendUint16(b, qtype)
	return binary.BigEndian.AppendUint16(b, 1) // class IN
}

func ntpRequest() []byte {
	b := make([]byte, 48)
	b[0] = 0x23 // LI 0, version 4, mode 3 (client)
	return b
}

// rpcNull is an ONC RPC call to procedure 0, which every RPC service answers.
func rpcNull(program, version uint32) []byte {
	b := make([]byte, 0, 40)
	for _, v := range []uint32{0x72fe1d13, 0, 2, program, version, 0, 0, 0, 0, 0} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	return b
}

func netbiosStatus() []byte {
	b := []byte{0x80, 0xf0, 0x00, 0x10, 0, 1, 0, 0, 0, 0, 0, 0, 0x20}
	b = append(b, "CK"+strings.Repeat("A", 30)...) // encoded wildcard name "*"
	return append(b, 0, 0x00, 0x21, 0x00, 0x01)
}

// snmpV3Discovery is an empty SNMPv3 request: agents reply with a report
// carrying their engine ID, whatever the community or users configured.
func snmpV3Discovery() []byte {
	return []byte{
		0x30, 0x3a, 0x02, 0x01, 0x03, 0x30, 0x0f, 0x02, 0x02, 0x4a, 0x69, 0x02,
		0x03, 0x00, 0xff, 0xe3, 0x04, 0x01, 0x04, 0x02, 0x01, 0x03, 0x04, 0x10,
		0x30, 0x0e, 0x04, 0x00, 0x02, 0x01, 0x00, 0x02, 0x01, 0x00, 0x04, 0x00,
		0x04, 0x00, 0x04, 0x00, 0x30, 0x12, 0x04, 0x00, 0x04, 0x00, 0xa0, 0x0c,
		0x02, 0x02, 0x37, 0xf0, 0x02, 0x01, 0x00, 0x02, 0x01, 0x00, 0x30, 0x00,
	}
}

// snmpV1Public is a v1 GetRequest with community "public".
func snmpV1Public() []byte {
	return []byte{
		0x30, 0x26, 0x02, 0x01, 0x00, 0x04, 0x06, 'p', 'u', 'b', 'l', 'i', 'c',
		0xa0, 0x19, 0x02, 0x04, 0x71, 0xb4, 0xb5, 0x68, 0x02, 0x01, 0x00, 0x02,
		0x01, 0x00, 0x30, 0x0b, 0x30, 0x09, 0x06, 0x05, 0x2b, 0x06, 0x01, 0x02,
		0x01, 0x05, 0x00,
	}
}

// quicVersionNegotiation is a long-header packet with a reserved version.
// A QUIC server answers it with a Version Negotiation packet. It must be at
// least 1200 bytes or servers drop it.
func quicVersionNegotiation() []byte {
	b := make([]byte, 1200)
	b[0] = 0xc0
	copy(b[1:], []byte{0x1a, 0x2a, 0x3a, 0x4a}) // reserved: forces negotiation
	b[5] = 8
	copy(b[6:], "portmon1") // destination connection ID
	b[14] = 8
	copy(b[15:], "portmon2") // source connection ID
	return b
}

// openVPNReset is a P_CONTROL_HARD_RESET_CLIENT_V2 packet.
func openVPNReset() []byte {
	b := []byte{0x38}
	b = append(b, "portmon1"...)    // session ID
	return append(b, 0, 0, 0, 0, 0) // no ACKs, packet ID 0
}

func ssdpSearch() []byte {
	return []byte("M-SEARCH * HTTP/1.1\r\n" +
		"HOST: 239.255.255.250:1900\r\n" +
		"MAN: \"ssdp:discover\"\r\n" +
		"MX: 1\r\n" +
		"ST: ssdp:all\r\n\r\n")
}

func stunBinding() []byte {
	b := []byte{0x00, 0x01, 0x00, 0x00, 0x21, 0x12, 0xa4, 0x42} // type, length, magic cookie
	return append(b, "portmonitor1"...)                         // transaction ID
}
