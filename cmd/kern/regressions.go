package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dshills/kern/compiler/diag"
	"github.com/dshills/kern/compiler/testrun"
)

const regressionDir = "kern.regressions"

// The command owns persistence. The runner only sees immutable inputs.
type corpus struct {
	dir     string
	cases   []testrun.Regression
	problem string
}

func (c corpus) diagnostics() []diag.Diagnostic {
	if c.problem == "" {
		return nil
	}
	return []diag.Diagnostic{diag.New("TEST_REGRESSION", c.dir, diag.Span{}, "%s", c.problem)}
}

func readCorpus(cwd, root string) corpus {
	if !filepath.IsAbs(root) {
		root = filepath.Join(cwd, root)
	}
	c := corpus{dir: filepath.Join(root, regressionDir)}
	if err := c.load(); err != nil {
		c.problem = err.Error()
	}
	return c
}

func (c *corpus) load() error {
	st, err := os.Lstat(c.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return fmt.Errorf("%s must be a directory, not a file or symlink", c.dir)
	}
	entries, err := os.ReadDir(c.dir)
	if err != nil {
		return err
	}
	seen := make(map[[2]string]bool)
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s must be a regular file", name)
		}
		data, err := os.ReadFile(filepath.Join(c.dir, name))
		if err != nil {
			return err
		}
		var r testrun.Regression
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&r); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if dec.Decode(new(any)) != io.EOF || r.Test == "" || r.Replay == "" {
			return fmt.Errorf("%s: expected one regression with test and replay", name)
		}
		key := [2]string{r.Test, r.Replay}
		if seen[key] {
			return fmt.Errorf("%s: duplicate replay for %s", name, r.Test)
		}
		seen[key] = true
		r.File = filepath.Join(regressionDir, name)
		c.cases = append(c.cases, r)
	}
	return nil
}

// Publish complete cases without replacing any file. Two runners capturing
// the same failure converge on a single file, even across processes.
func (c *corpus) save(r testrun.Regression) (string, error) {
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	digest := sha256.Sum256(data)
	// Names come from compiler-discovered properties. Keep a readable
	// prefix while bounding the filename even for long identifiers.
	prefix := r.Test[strings.LastIndexByte(r.Test, '.')+1:]
	name := fmt.Sprintf("%.40s-%x.json", filepath.Base(prefix), digest[:12])
	r.File = filepath.Join(regressionDir, name)
	for _, old := range c.cases {
		if old.Test == r.Test && old.Replay == r.Replay {
			if !slices.Equal(old.Arguments, r.Arguments) {
				return "", fmt.Errorf("conflicting arguments in %s", old.File)
			}
			return old.File, nil
		}
	}
	if err := os.Mkdir(c.dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	if st, err := os.Lstat(c.dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("invalid regression directory %s", c.dir)
	}
	project, err := os.OpenRoot(filepath.Dir(c.dir))
	if err != nil {
		return "", err
	}
	defer func() { _ = project.Close() }()
	dir, err := project.OpenRoot(regressionDir)
	if err != nil {
		return "", err
	}
	defer func() { _ = dir.Close() }()
	tmp := ".capture-" + rand.Text()
	f, err := dir.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return "", err
	}
	defer func() { _ = dir.Remove(tmp) }()
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := dir.Link(tmp, name); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
		prior, readErr := dir.ReadFile(name)
		if readErr != nil || !bytes.Equal(prior, data) {
			return "", fmt.Errorf("refusing to overwrite %s", r.File)
		}
	}
	c.cases = append(c.cases, r)
	slices.SortFunc(c.cases, func(a, b testrun.Regression) int { return strings.Compare(a.File, b.File) })
	return r.File, nil
}

func capturable(t testrun.TestResult) bool {
	return t.Prop != nil && t.Prop.Replay != "" && t.Prop.Regression == "" && (t.Status == "fail" || t.Status == "mismatch")
}

func (c *corpus) capture(tests []testrun.TestResult) ([]string, []diag.Diagnostic) {
	var paths []string
	for _, test := range tests {
		p := test.Prop
		if !capturable(test) {
			continue
		}
		path, err := c.save(testrun.Regression{Test: test.Name, Replay: p.Replay, Arguments: p.Arguments})
		if err != nil {
			return paths, []diag.Diagnostic{diag.New("TEST_REGRESSION", c.dir, diag.Span{}, "cannot capture %s: %v", test.Name, err)}
		}
		p.Captured = path
		paths = append(paths, path)
	}
	return paths, nil
}
