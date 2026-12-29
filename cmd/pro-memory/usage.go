package main

import (
	"flag"
	"fmt"
	"sort"
	"time"

	"github.com/Zker67/pro-memory/internal/recall"
)

type usageCounts struct {
	Requests            int   `json:"requests"`
	ReportedInputTokens int64 `json:"reported_input_tokens"`
	UnreportedRequests  int   `json:"unreported_requests"`
	Errors              int   `json:"errors"`
	RequestBytes        int64 `json:"request_bytes"`
	ElapsedMS           int64 `json:"elapsed_ms"`
}

func (c *usageCounts) add(u recall.JevUsage) {
	c.Requests++
	c.RequestBytes += int64(u.RequestBytes)
	c.ElapsedMS += u.ElapsedMS
	if u.Failed || u.HTTPStatus < 200 || u.HTTPStatus >= 300 {
		c.Errors++
	}
	if u.InputTokens == nil {
		c.UnreportedRequests++
	} else {
		c.ReportedInputTokens += *u.InputTokens
	}
}

type usageReport struct {
	Days      int                    `json:"days"`
	Total     usageCounts            `json:"total"`
	ByStage   map[string]usageCounts `json:"by_stage"`
	ByModel   map[string]usageCounts `json:"by_model"`
	Estimated map[string]int64       `json:"estimated_input_tokens,omitempty"`
	Skipped   int                    `json:"skipped_lines"`
}

func cmdUsage(homeDir string, args []string) error {
	fs := flag.NewFlagSet("usage", flag.ContinueOnError)
	days := fs.Int("days", 7, "Rolling 24-hour periods to include (0 for all recorded requests)")
	asJSON := fs.Bool("json", false, "Output JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	const day = 24 * time.Hour
	const maxDays = int((1<<63 - 1) / day)
	if fs.NArg() != 0 || *days < 0 || *days > maxDays {
		return fmt.Errorf("usage expects --days between 0 and %d and optional --json", maxDays)
	}
	var since time.Time
	if *days > 0 {
		since = time.Now().Add(-time.Duration(*days) * day)
	}

	report := usageReport{Days: *days, ByStage: make(map[string]usageCounts), ByModel: make(map[string]usageCounts)}
	var sharedRoute float64
	skipped, err := recall.ReadJevUsage(homeDir, since, func(u recall.JevUsage) {
		report.Total.add(u)
		stage := report.ByStage[u.Stage]
		stage.add(u)
		report.ByStage[u.Stage] = stage
		model := report.ByModel[u.Model]
		model.add(u)
		report.ByModel[u.Model] = model
		if u.Stage == "route_rank" && u.InputTokens != nil {
			sharedRoute += float64(*u.InputTokens) * u.RouteShare
		}
	})
	if err != nil {
		return err
	}
	report.Skipped = skipped
	// Count each physical request once. Round only after summing the shares,
	// and use the remainder for ranking so no token is counted twice.
	shared := report.ByStage["route_rank"]
	if shared.Requests > shared.UnreportedRequests {
		route := int64(sharedRoute + 0.5)
		report.Estimated = map[string]int64{
			"project_route": report.ByStage["project_route"].ReportedInputTokens + route,
			"memory_rank":   report.ByStage["memory_rank"].ReportedInputTokens + shared.ReportedInputTokens - route,
		}
	}
	if *asJSON {
		printJSON(report)
	} else {
		report.print()
	}
	return nil
}

func (r usageReport) print() {
	if r.Skipped > 0 {
		fmt.Printf("Skipped %d invalid usage records.\n", r.Skipped)
	}
	if r.Total.Requests == 0 {
		fmt.Println("No Jev requests recorded in this period.")
		return
	}
	if r.Days == 0 {
		fmt.Println("Jev input usage (all recorded requests)")
	} else {
		fmt.Printf("Jev input usage (last %d days)\n", r.Days)
	}
	fmt.Printf("%-18s %8s %12s %10s %7s %12s %8s\n", "Stage", "Requests", "Input tokens", "Unreported", "Errors", "Bytes", "Avg ms")
	row := func(name string, c usageCounts) {
		fmt.Printf("%-18s %8d %12d %10d %7d %12d %8.1f\n", name, c.Requests, c.ReportedInputTokens, c.UnreportedRequests, c.Errors, c.RequestBytes, float64(c.ElapsedMS)/float64(c.Requests))
	}
	for _, name := range []string{"project_route", "memory_rank", "route_rank", "memory_verify", "write_check"} {
		if counts, ok := r.ByStage[name]; ok {
			row(name, counts)
		}
	}
	row("Total", r.Total)
	fmt.Println("By model")
	var models []string
	for model := range r.ByModel {
		models = append(models, model)
	}
	sort.Strings(models)
	for _, model := range models {
		row(model, r.ByModel[model])
	}
	if r.Total.UnreportedRequests > 0 {
		fmt.Println("Unreported requests have no input token count and are excluded from token totals.")
	}
	if r.Total.Errors > 0 {
		fmt.Println("Errors include transport, HTTP and response decoding failures.")
	}
	if r.Estimated != nil {
		fmt.Printf("Estimated totals after splitting route_rank (already included above)  project_route=%d memory_rank=%d\n", r.Estimated["project_route"], r.Estimated["memory_rank"])
	}
}
