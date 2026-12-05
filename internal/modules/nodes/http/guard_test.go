package http

import (
	"errors"
	"net/netip"
	"testing"
)

func TestIsPublic(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1", false},
		{"127.10.0.1", false},
		{"10.0.0.5", false},
		{"172.16.0.1", false},
		{"192.168.1.10", false},
		{"169.254.169.254", false},
		{"0.0.0.0", false},
		{"0.1.2.3", false},
		{"100.100.100.200", false},
		{"224.0.0.1", false},
		{"::1", false},
		{"::", false},
		{"fe80::1", false},
		{"fc00::1", false},
		{"fd12:3456::1", false},
		{"::ffff:127.0.0.1", false},
		{"::ffff:8.8.8.8", false},
		{"::7f00:1", false},
		{"::808:808", false},
		{"64:ff9b::a00:5", false},
		{"64:ff9b::808:808", false},
		{"64:ff9b:1::a00:5", false},
		{"2002:a00:5::1", false},
		{"2002:808:808::1", false},
		{"ff02::1", false},
		{"192.0.0.8", false},
		{"192.0.2.10", false},
		{"198.18.0.1", false},
		{"198.19.255.254", false},
		{"198.51.100.7", false},
		{"203.0.113.9", false},
		{"240.0.0.1", false},
		{"255.255.255.255", false},
		{"fec0::1", false},
		{"2001::1", false},
		{"2001:db8::1", false},
		{"8.8.8.8", true},
		{"93.184.216.34", true},
		{"172.32.0.1", true},
		{"2606:4700:4700::1111", true},
		{"198.20.0.1", true},
		{"2001:4860:4860::8888", true},
	}
	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			if got := isPublic(netip.MustParseAddr(tt.addr)); got != tt.want {
				t.Errorf("isPublic(%s) = %v, want %v", tt.addr, got, tt.want)
			}
		})
	}
}

func TestRefusePrivateChecksTheDialedAddress(t *testing.T) {
	tests := []struct {
		address string
		blocked bool
	}{
		{"127.0.0.1:80", true},
		{"[::1]:443", true},
		{"[fe80::1%eth0]:80", true},
		{"not an address", true},
		{"8.8.8.8:443", false},
		{"[2606:4700:4700::1111]:443", false},
	}
	for _, tt := range tests {
		t.Run(tt.address, func(t *testing.T) {
			err := refusePrivate("tcp", tt.address, nil)
			if got := errors.Is(err, ErrBlockedAddress); got != tt.blocked {
				t.Errorf("refusePrivate(%s) = %v, want blocked %v", tt.address, err, tt.blocked)
			}
		})
	}
}
