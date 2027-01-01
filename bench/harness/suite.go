package main

import (
	"fmt"
	"math"
)

// Average log ratios within each round first. A machine-wide slowdown can
// affect all workloads together, so a round contributes just one observation.
func suiteThroughput(rows []*row, rounds int) string {
	if validateRuns(rounds) != nil {
		return ""
	}
	logs := make([]float64, rounds)
	for _, w := range allWorkloads {
		var kern, c *row
		for _, r := range rows {
			if r.workload != w || r.cfg != "release" || !r.isMain() {
				continue
			}
			switch r.lang {
			case "kern":
				if kern != nil {
					return ""
				}
				kern = r
			case "c":
				if c != nil {
					return ""
				}
				c = r
			}
		}
		if kern == nil || c == nil {
			return ""
		}
		for _, r := range []*row{kern, c} {
			if !built(r) || len(r.errs) != 0 || len(r.runs) != rounds {
				return fmt.Sprintf("Full-suite kern/C throughput unavailable (%s incomplete).\n\n", w)
			}
			seen := make([]bool, rounds)
			first := kern.runs[0]
			for _, x := range r.runs {
				if x.round < 0 || x.round >= rounds || seen[x.round] || x.ns == 0 || x.ops == 0 || x.ops != first.ops || x.checksum != first.checksum {
					return fmt.Sprintf("Full-suite kern/C throughput unavailable (%s invalid or inconsistent).\n\n", w)
				}
				seen[x.round] = true
			}
		}
		for k, ratio := range pairedRatios(kern, c, throughput) {
			logs[k] += math.Log(ratio)
		}
	}
	for k := range logs {
		logs[k] /= float64(len(allWorkloads))
	}
	mean, half := meanCI(logs)
	return fmt.Sprintf("Full-suite kern/C throughput %.3f× (95%% CI %.3f–%.3f, %d paired rounds, equal weight across %d primary release workloads).\n\n", math.Exp(mean), math.Exp(mean-half), math.Exp(mean+half), rounds, len(allWorkloads))
}
