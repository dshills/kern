package opt

import (
	"fmt"

	"github.com/dshills/kern/compiler/ir"
)

// Options selects the passes: Inline is on for `--opt release` and off for
// `--opt debug`, where every call stays so the debugger steps into helpers.
type Options struct {
	Inline bool
	// InlineLibrary copies small library bodies into their callers after
	// the proof pass (specs/inline-library): only where the program runs
	// (the interpreter, native builds, kern test), never for the show-*
	// commands, whose user-level facts read library calls as calls.
	InlineLibrary bool
	// MergeReturns merges ret blocks that differ only in a union tag or a
	// constant before the inliner runs (specs/merge-returns): like
	// InlineLibrary, only where the program runs, since the merged block
	// keeps one source position of the loads and calls it shares.
	MergeReturns bool
	// HoistChecks lifts first-iteration loop-body bounds checks on
	// monotone-decreasing or constant-bounded locals into a guarded pre-loop
	// check before Prove runs: like MergeReturns and InlineLibrary, only
	// where the program runs so user-level show-bounds-checks counts stay
	// exact.
	HoistChecks bool
	// AlignLoopBounds rounds byte-loop limits down to a whole stride after
	// bounds proofs have used the original source comparison.
	AlignLoopBounds bool
	// SkipProve omits the bounds-check proof pass for fast debug builds
	// (where all runtime checks remain active and clang compiles at -O0).
	SkipProve bool
}

// OptionsFor maps a build configuration's opt level to the passes the
// analysis commands see.
func OptionsFor(optLevel string) Options { return Options{Inline: optLevel == "release"} }

// ExecOptionsFor maps an opt level to the passes of a program that runs:
// in release all optimization passes plus Prove run; in debug Prove is skipped
// for fast compile turnaround while keeping every runtime check intact.
func ExecOptionsFor(optLevel string) Options {
	release := optLevel == "release"
	return Options{Inline: release, InlineLibrary: release, MergeReturns: release, HoistChecks: release, AlignLoopBounds: release, SkipProve: !release}
}

// Run applies the passes to a lowered module in the fixed order
// validate, merge-returns, validate, inline, validate, hoist checks,
// validate, prove and align loop bounds, validate,
// inline-library, validate (PLAN.md 6.1, specs/merge-returns,
// specs/inline-library). An error
// names the pass after which the IR failed validation; nothing later runs.
func Run(mod *ir.Module, o Options) error {
	if errs := ir.Validate(mod); len(errs) > 0 {
		return fmt.Errorf("lowering: %w", errs[0])
	}
	if o.MergeReturns {
		MergeReturns(mod)
		if errs := ir.Validate(mod); len(errs) > 0 {
			return fmt.Errorf("merge-returns: %w", errs[0])
		}
	}
	if o.Inline {
		Inline(mod)
		if errs := ir.Validate(mod); len(errs) > 0 {
			return fmt.Errorf("inline: %w", errs[0])
		}
	}
	if o.HoistChecks {
		HoistChecks(mod)
		if errs := ir.Validate(mod); len(errs) > 0 {
			return fmt.Errorf("hoist-checks: %w", errs[0])
		}
	}
	if !o.SkipProve {
		proveModule(mod, o.AlignLoopBounds)
		if errs := ir.Validate(mod); len(errs) > 0 {
			return fmt.Errorf("prove: %w", errs[0])
		}
	}
	if o.InlineLibrary {
		InlineLibrary(mod)
		if errs := ir.Validate(mod); len(errs) > 0 {
			return fmt.Errorf("inline-library: %w", errs[0])
		}
	}
	return nil
}
