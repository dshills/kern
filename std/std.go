// Package std embeds the kern standard-library sources (std/*.kern) so the
// compiler, tools and documentation share a single authoritative copy.
package std

import (
	"embed"
	"strings"
)

//go:embed *.kern
var fs embed.FS

// Read returns the embedded source bytes of std/<name>.kern.
func Read(name string) ([]byte, error) {
	return fs.ReadFile(name + ".kern")
}

// Names returns the module names (without the ".kern" suffix) of all embedded
// standard-library files, in lexical order.
func Names() []string {
	ents, err := fs.ReadDir(".")
	if err != nil {
		panic(err)
	}
	var out []string
	for _, e := range ents {
		if name, ok := strings.CutSuffix(e.Name(), ".kern"); ok {
			out = append(out, name)
		}
	}
	return out
}
