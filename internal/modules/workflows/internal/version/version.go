package version

import (
	"errors"
	"time"

	"github.com/idpedro/gowtf/internal/modules/workflows/internal/compiler"
)

var ErrNotFound = errors.New("workflow version not found")

type Version struct {
	ID          string
	WorkspaceID string
	Graph       compiler.Compiled
	CreatedAt   time.Time
}
