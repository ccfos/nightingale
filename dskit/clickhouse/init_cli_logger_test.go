package clickhouse

import (
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func closedLocalAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestInitCli_NoStdoutOnNativeConnectError(t *testing.T) {
	if prot := os.Getenv("TEST_CK_INITCLI_HELPER_PROTOCOL"); prot != "" {
		addr := os.Getenv("TEST_CK_INITCLI_HELPER_ADDR")
		if prot == "empty" {
			prot = ""
		}
		ck := &Clickhouse{
			Nodes:    []string{addr},
			User:     "default",
			Password: "",
			Protocol: prot,
		}
		if err := ck.InitCli(); err == nil {
			os.Exit(2)
		}
		return
	}

	for _, tc := range []struct {
		name     string
		protocol string
	}{
		{name: "explicit_native", protocol: "native"},
		{name: "fallback_native", protocol: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr := closedLocalAddr(t)
			cmd := exec.Command(os.Args[0], "-test.run=^TestInitCli_NoStdoutOnNativeConnectError$")
			cmd.Env = append(os.Environ(),
				"TEST_CK_INITCLI_HELPER_PROTOCOL="+tc.protocol,
				"TEST_CK_INITCLI_HELPER_ADDR="+addr,
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("helper failed: %v, output=%q", err, string(out))
			}
			if strings.Contains(string(out), "failed to initialize database") {
				t.Fatalf("unexpected gorm stdout error output for %s: %q", tc.name, string(out))
			}
		})
	}
}
