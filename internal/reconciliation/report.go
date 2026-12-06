package reconciliation

import (
	"encoding/csv"
	"io"
	"sort"
	"time"
)

type DailyGroup struct {
	Currency string  `json:"currency"`
	Finding  Finding `json:"finding"`
	Status   string  `json:"status"`
	Count    int     `json:"count"`
}
type DailyReport struct {
	Date         string       `json:"date"`
	RunCount     int          `json:"run_count"`
	FindingCount int          `json:"finding_count"`
	Complete     bool         `json:"complete"`
	Groups       []DailyGroup `json:"groups"`
	Note         string       `json:"note"`
}

func BuildDailyReport(runs []SavedRun, day time.Time) DailyReport {
	date := day.UTC().Format("2006-01-02")
	counts := map[DailyGroup]int{}
	report := DailyReport{Date: date, Complete: true, Groups: []DailyGroup{}, Note: "Aggregates retained reconciliation runs only; run coverage remains limited to internal wallet transfers and synthetic funding. This is not a financial-close certificate."}
	for _, run := range runs {
		if run.CreatedAt.UTC().Format("2006-01-02") != date {
			continue
		}
		report.RunCount++
		if !run.Complete {
			report.Complete = false
		}
		for _, finding := range run.Findings {
			group := DailyGroup{Currency: finding.Currency, Finding: finding.Finding, Status: finding.Status}
			counts[group]++
			report.FindingCount++
		}
	}
	for group, count := range counts {
		group.Count = count
		report.Groups = append(report.Groups, group)
	}
	sort.Slice(report.Groups, func(i, j int) bool {
		a, b := report.Groups[i], report.Groups[j]
		if a.Currency != b.Currency {
			return a.Currency < b.Currency
		}
		if a.Finding != b.Finding {
			return a.Finding < b.Finding
		}
		return a.Status < b.Status
	})
	if report.RunCount == 0 {
		report.Complete = false
	}
	return report
}

type RunComparison struct {
	FromRunID      string   `json:"from_run_id"`
	ToRunID        string   `json:"to_run_id"`
	AddedCount     int      `json:"added_count"`
	ResolvedCount  int      `json:"resolved_count"`
	UnchangedCount int      `json:"unchanged_count"`
	Added          []Result `json:"added"`
	Resolved       []Result `json:"resolved"`
	Note           string   `json:"note"`
}

func CompareRuns(before, after SavedRun) RunComparison {
	key := func(r Result) string {
		return r.Reference + "\x00" + string(r.Finding) + "\x00" + r.Currency + "\x00" + r.Status
	}
	old := map[string]Result{}
	next := map[string]Result{}
	for _, f := range before.Findings {
		old[key(f)] = f
	}
	for _, f := range after.Findings {
		next[key(f)] = f
	}
	out := RunComparison{FromRunID: before.ID, ToRunID: after.ID, Added: []Result{}, Resolved: []Result{}, Note: "Compares finding keys between two retained snapshots; added/resolved findings are not proof of financial settlement or correctness."}
	for k, f := range next {
		if _, ok := old[k]; ok {
			out.UnchangedCount++
		} else {
			out.Added = append(out.Added, f)
		}
	}
	for k, f := range old {
		if _, ok := next[k]; !ok {
			out.Resolved = append(out.Resolved, f)
		}
	}
	sort.Slice(out.Added, func(i, j int) bool { return key(out.Added[i]) < key(out.Added[j]) })
	sort.Slice(out.Resolved, func(i, j int) bool { return key(out.Resolved[i]) < key(out.Resolved[j]) })
	out.AddedCount = len(out.Added)
	out.ResolvedCount = len(out.Resolved)
	return out
}
func WriteDailyCSV(w io.Writer, report DailyReport) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"date", "currency", "finding", "status", "count"}); err != nil {
		return err
	}
	for _, g := range report.Groups {
		if err := cw.Write([]string{report.Date, g.Currency, string(g.Finding), g.Status, itoa(g.Count)}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
