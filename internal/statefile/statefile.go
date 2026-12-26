// Package statefile reads and writes the JSON files bc keeps for itself.
package statefile

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"

	"github.com/arashizadi/bc/internal/atomicfile"
)

// options accept file names that are not UTF-8 (Unix names are bytes): their bad bytes
// become U+FFFD instead of making every later save or load fail.
var options = jsontext.AllowInvalidUTF8(true)

// Marshal encodes v on one line.
func Marshal(v any) ([]byte, error) { return json.Marshal(v, options) }

// Unmarshal decodes b into v.
func Unmarshal(b []byte, v any) error { return json.Unmarshal(b, v, options) }

// Save writes v to path, indented, replacing the file in one step.
func Save(path string, v any) error {
	b, err := json.Marshal(v, options, jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	return atomicfile.WriteFile(path, b, 0o644)
}

// Load reads path into v. It reports false when there is no such file. A file that cannot
// be decoded is copied to path.damaged, so a later save does not destroy what it held.
func Load(path string, v any) (bool, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := Unmarshal(b, v); err != nil {
		if werr := atomicfile.WriteFile(path+".damaged", b, 0o600); werr != nil {
			return false, fmt.Errorf("%s: %w", path, err)
		}
		return false, fmt.Errorf("%s: %w (copy kept in %s.damaged)", path, err, path)
	}
	return true, nil
}
