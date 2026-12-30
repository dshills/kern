package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/dshills/kern/compiler/testrun"
)

type propertyFlags struct {
	capture bool
	fuzz    bool
	cases   int
	seed    *uint64
	replay  string
}

func coverageSummary(c *testrun.GuideStats) string {
	return fmt.Sprintf("fuzz · %s · %s retained · %s", counted(c.Edges, "edge"), counted(c.Corpus, "input"), counted(c.Mutations, "mutation"))
}

func counted(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func (p *propertyFlags) matches(arg string) bool {
	key, _, _ := strings.Cut(arg, "=")
	return arg == "--fuzz" || arg == "--capture" || key == "--cases" || key == "--seed" || key == "--replay"
}

func (p *propertyFlags) parse(arg string) error {
	k, v, _ := strings.Cut(arg, "=")
	switch k {
	case "--fuzz":
		p.fuzz = true
	case "--capture":
		p.capture = true
	case "--cases":
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100000 {
			return fmt.Errorf("--cases must be a whole number from 1 to 100000")
		}
		p.cases = n
	case "--seed":
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return fmt.Errorf("--seed must be an unsigned 64-bit integer")
		}
		p.seed = &n
	case "--replay":
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("--replay requires a hex tape or - for the empty tape")
		}
		if _, err := testrun.ParseTape(v); err != nil {
			return fmt.Errorf("--replay: %w", err)
		}
		p.replay = v
	}
	if p.fuzz && p.replay != "" {
		return fmt.Errorf("--fuzz cannot be combined with --replay")
	}
	if p.cases != 0 && p.replay != "" {
		return fmt.Errorf("--replay runs one case and cannot be combined with --cases")
	}
	return nil
}
