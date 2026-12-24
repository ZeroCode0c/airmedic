//go:build !linux

package dnsconf

import (
	"context"
	"net/netip"
)

func nmSetDNS(context.Context, string, []netip.Addr, []netip.Addr, bool) error { return errFallback }
