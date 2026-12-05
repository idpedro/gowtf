package nodes_test

import (
	"strings"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

func TestParsePathErrorsNameThePackage(t *testing.T) {
	for _, path := range []string{"trigger..x", "steps.a", "steps.a.status.x", "event.x"} {
		t.Run(path, func(t *testing.T) {
			_, err := nodes.ParsePath(path)
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.HasPrefix(err.Error(), "nodes: ") {
				t.Fatalf("error %q does not start with the package name", err)
			}
		})
	}
}
