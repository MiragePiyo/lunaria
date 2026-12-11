package tools

import (
	"context"
	"net"
	"testing"
)

func TestValidateURL(t *testing.T) {
	orig := LookupIP
	t.Cleanup(func() { LookupIP = orig })
	LookupIP = func(ctx context.Context, host string) ([]net.IP, error) {
		switch host {
		case "example.com":
			return []net.IP{net.ParseIP("93.184.216.34")}, nil
		case "rebind.test":
			return []net.IP{net.ParseIP("10.1.2.3")}, nil
		default:
			return nil, context.DeadlineExceeded
		}
	}
	ctx := context.Background()
	if _, err := ValidateURL(ctx, "https://example.com/a"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"http://127.0.0.1/",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.5/",
		"http://192.168.0.2/x",
		"http://[::1]/",
		"http://100.64.0.1/",
		"ftp://example.com/",
		"http://user:pass@example.com/",
		"http://localhost/",
		"https://rebind.test/secret",
		"http://metadata.google.internal/",
	} {
		if _, err := ValidateURL(ctx, raw); err == nil {
			t.Fatalf("allowed %s", raw)
		}
	}
}
