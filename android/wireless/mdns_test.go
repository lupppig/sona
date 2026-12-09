package wireless

import (
	"encoding/binary"
	"net"
	"reflect"
	"testing"
)

// response builds an mDNS answer the way responders do: a PTR to the
// instance, then its SRV and the host's A record, names compressed.
func response() []byte {
	b := make([]byte, 12)
	binary.BigEndian.PutUint16(b[6:], 1)  // one answer
	binary.BigEndian.PutUint16(b[10:], 2) // two additional records
	service := len(b)
	b = appendName(b, ConnectService)
	b = binary.BigEndian.AppendUint16(b, typePTR)
	b = append(b, 0, 1, 0, 0, 0, 120)
	inst := []byte{27}
	inst = append(inst, "adb-1323945515003058-XJmMWv"...)
	inst = binary.BigEndian.AppendUint16(inst, 0xc000|uint16(service))
	b = binary.BigEndian.AppendUint16(b, uint16(len(inst)))
	instance := len(b)
	b = append(b, inst...)

	b = binary.BigEndian.AppendUint16(b, 0xc000|uint16(instance))
	b = binary.BigEndian.AppendUint16(b, typeSRV)
	b = append(b, 0x80, 1, 0, 0, 0, 120)
	host := appendName(nil, "Android.local.")
	b = binary.BigEndian.AppendUint16(b, uint16(6+len(host)))
	b = append(b, 0, 0, 0, 0)
	b = binary.BigEndian.AppendUint16(b, 43563)
	hostAt := len(b)
	b = append(b, host...)

	b = binary.BigEndian.AppendUint16(b, 0xc000|uint16(hostAt))
	b = binary.BigEndian.AppendUint16(b, typeA)
	b = append(b, 0x80, 1, 0, 0, 0, 120, 0, 4, 192, 168, 100, 5)
	return b
}

func TestParseServices(t *testing.T) {
	got := parseServices(response(), ConnectService)
	want := []Service{{Instance: "adb-1323945515003058-XJmMWv", Port: 43563, IPs: []net.IP{net.IPv4(192, 168, 100, 5).To4()}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if got := parseServices(response(), PairingService); got != nil {
		t.Errorf("another service: %+v", got)
	}
	for n := range response() {
		parseServices(response()[:n], ConnectService) // mustn't panic
	}
}
