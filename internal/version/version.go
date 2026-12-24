// Package version says which build of openplan this process is.
package version

import (
	"os"
	"strings"
)

// ImagePath is where the api and executor images hold their version, written
// as each image's last layer (Dockerfile.api, Dockerfile.executor). It is part
// of the image, not an environment variable, so nothing that starts a
// container can claim another version for it.
const ImagePath = "/etc/openplan-version"

// dev is every build the workflows didn't publish: go run, a local image
// build. Nothing records what such a build was made from.
const dev = "dev"

// Read is the version the file at path holds: v and a release's number, or
// sha- and the commit any other published image was built from. It is dev when
// the file isn't there or is empty.
func Read(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return dev
	}
	if version := strings.TrimSpace(string(raw)); version != "" {
		return version
	}
	return dev
}
