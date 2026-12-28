package model_test

import (
	"strings"
	"testing"

	"github.com/go-kure/launcher/pkg/oam"
)

// The certificate kind checks the value a model input gives, not the expression
// (go-kure/launcher#2131).
func TestCertificateNames_ReadTheInputValue(t *testing.T) {
	const parts = `    - id: cert
      name: cert
      type: certificate@v1
      properties:
        secretName: web-tls
        issuerRef:
          name: ca
        ipAddresses: ["${ inputs.address }"]
`
	tr, _ := registered(t, classModel("    address:\n      type: string\n", parts))
	build := func(address string) error {
		_, err := objects(t, tr, []oam.Component{{Name: "orders", Type: webappType, Properties: map[string]any{"address": address}}}, nil)
		return err
	}
	if err := build("192.0.2.10"); err != nil {
		t.Fatalf("an address: %v", err)
	}
	if err := build("10.0.0.300"); err == nil || !strings.Contains(err.Error(), "ipAddresses[0]: not an IP address") {
		t.Errorf("err = %v, want the refusal of ipAddresses[0]", err)
	}
}
