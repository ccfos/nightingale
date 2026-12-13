package statik

import (
	_ "embed"
	"net/http"
	"sync"

	"github.com/rakyll/statik/fs"
)

//go:embed assets.zip
var assetsZIP string

var fileSystem = sync.OnceValues(fs.New)

// FileSystem shares the immutable frontend tree between the HTTP and mTLS listeners.
func FileSystem() (http.FileSystem, error) {
	return fileSystem()
}

func init() {
	fs.Register(assetsZIP)
}
