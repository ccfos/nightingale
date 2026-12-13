package aop

import "testing"

func TestSiteVPNPairingBodyCannotBeLogged(t *testing.T) {
	const path = "/api/n9e/site-vpn/pair"
	config := LoggerConfig{PrintBodyPaths: func() map[string]struct{} {
		return map[string]struct{}{path: {}}
	}}
	if config.ContainsPath(path) {
		t.Fatal("site pairing code can be printed in an access log")
	}
}
