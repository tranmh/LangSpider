package ask

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"langspider/internal/graph"
)

// resultFacts are the numbers about a result that the model must not find out by
// counting, which it does badly.
type resultFacts struct {
	Rows      int `json:"rows"` // all, not only those that the model gets
	RowsGiven int `json:"rowsGiven"`
	Value     any `json:"value,omitempty"` // of a result that is one number
	// MayHaveMore is set if the query stopped at its own LIMIT.
	MayHaveMore bool `json:"mayHaveMore,omitempty"`
	// RowsPer counts the rows by columns that hold a distance.
	RowsPer map[string]map[string]int `json:"rowsPer,omitempty"`
	Answer  string                    `json:"answer,omitempty"` // of a built-in question
}

type summaryInput struct {
	Question string      `json:"question"`
	Query    string      `json:"query"` // what it does, in words
	Facts    resultFacts `json:"facts"`
	Columns  []string    `json:"columns"`
	First    [][]any     `json:"firstRows"`
}

var lastLimit = regexp.MustCompile(`(?i)\bLIMIT\s+(\d+)\s*;?\s*$`)

var distanceColumn = regexp.MustCompile(`(?i)^(depth|distance|levels?|steps?|layer)$`)

func factsOfResult(r *Result) resultFacts {
	f := resultFacts{Rows: r.totalRows, Answer: r.statement}
	if len(r.Rows) == 1 && len(r.Columns) == 1 {
		if _, ok := number(r.Rows[0][0]); ok {
			f.Value = r.Rows[0][0]
		}
	}
	if m := lastLimit.FindStringSubmatch(r.Cypher); m != nil && r.Builtin == nil && r.totalRows > 1 && m[1] == strconv.Itoa(r.totalRows) {
		f.MayHaveMore = true
	}
	if len(r.Rows) < r.totalRows || f.MayHaveMore {
		return f
	}
	for i, column := range r.Columns {
		if !distanceColumn.MatchString(column) {
			continue
		}
		per := map[string]int{}
		for _, row := range r.Rows {
			if n, ok := number(row[i]); ok {
				per[strconv.FormatFloat(n, 'f', -1, 64)]++
			}
		}
		// With a row for each distance there is nothing to count.
		if len(per) > 0 && len(per) < len(r.Rows) {
			if f.RowsPer == nil {
				f.RowsPer = map[string]map[string]int{}
			}
			f.RowsPer[column] = per
		}
	}
	return f
}

// summarise has the model put a result in words. If these have a number that is
// not in the result, they are dropped.
func summarise(ctx context.Context, provider Provider, question string, result *Result) error {
	input := summaryInput{Question: question, Query: result.Explanation, Facts: factsOfResult(result), Columns: result.Columns, First: [][]any{}}
	size := 0
	for _, row := range result.Rows[:min(len(result.Rows), maxSummaryRows)] {
		cells := make([]any, len(row))
		for i, v := range row {
			cells[i] = brief(v)
		}
		if size += len(data(cells)); size > maxSummaryData {
			break
		}
		input.First = append(input.First, cells)
	}
	input.Facts.RowsGiven = len(input.First)
	answer, err := provider.Generate(ctx, summaryPrompt, []Message{{Text: "<result>\n" + data(input) + "\n</result>"}})
	if err != nil {
		return err
	}
	result.Usage.add(answer.Usage)
	summary := strings.TrimSpace(answer.Text)
	if wrong := unfounded(summary, input); wrong != "" {
		log.Printf("summarise: dropped, as %s is not in the result", wrong)
		return nil
	}
	result.Summary = clip(summary, maxSummary)
	return nil
}

var (
	// Numbers that stand alone, not those in names, paths and versions.
	numbers = regexp.MustCompile(`(?:^|[^\w./#:@\\-])(\d+(?:[.,]\d+)*)( ?(?:%|percent))?`)
	words   = regexp.MustCompile(`(?i)\b(six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty)\b`)
	// Smaller ones are often about something else than the result: “two others”.
	wordValues = []string{"six", "seven", "eight", "nine", "ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen", "twenty"}
)

// unfounded returns a number in a summary that the model did not get and so must
// have counted, calculated or made up.
func unfounded(summary string, input summaryInput) string {
	var known []float64
	var collect func(v any)
	collect = func(v any) {
		switch v := v.(type) {
		case string:
			for _, m := range numbers.FindAllStringSubmatch(v, -1) {
				known = append(known, readings(m[1])...)
			}
			for _, w := range words.FindAllString(v, -1) {
				known = append(known, wordValue(w))
			}
		case []any:
			for _, item := range v {
				collect(item)
			}
		default:
			if n, ok := number(v); ok {
				known = append(known, n)
			}
		}
	}
	known = append(known, 0, 1, float64(input.Facts.Rows))
	collect(input.Question)
	collect(input.Query)
	collect(input.Facts.Answer)
	collect(input.Facts.Value)
	for _, per := range input.Facts.RowsPer {
		for distance, n := range per {
			collect(distance)
			known = append(known, float64(n))
		}
	}
	for _, row := range input.First {
		collect(row)
	}
	for _, m := range numbers.FindAllStringSubmatchIndex(summary, -1) {
		text := summary[m[2]:m[3]]
		if end := m[3]; end < len(summary) && regexp.MustCompile(`^[\w/#:@-]`).MatchString(summary[end:]) {
			continue // the beginning of a name, or an ordinal
		}
		if !slices.ContainsFunc(readings(text), func(n float64) bool { return isKnown(n, text, m[4] >= 0, known) }) {
			return text
		}
	}
	for _, w := range words.FindAllString(summary, -1) {
		if !slices.Contains(known, wordValue(w)) {
			return w
		}
	}
	return ""
}

// isKnown accepts a rounded number too, and a share as a percentage.
func isKnown(n float64, text string, percent bool, known []float64) bool {
	decimals := 0
	if i := strings.LastIndexAny(text, ".,"); i >= 0 && n != math.Trunc(n) {
		decimals = len(text) - i - 1
	}
	tolerance := 0.5*math.Pow10(-decimals) + 1e-9
	return slices.ContainsFunc(known, func(k float64) bool {
		if k == math.Trunc(k) {
			return n == k || percent && k == 1 && n == 100
		}
		return math.Abs(n-k) <= tolerance || percent && math.Abs(n-100*k) <= tolerance
	})
}

// readings are the values that a number may have: 1,234 in English is 1.234 in
// German.
func readings(text string) []float64 {
	var values []float64
	if n, err := strconv.ParseFloat(strings.NewReplacer(",", "", ".", "").Replace(text), 64); err == nil && (!strings.ContainsAny(text, ",.") || grouped.MatchString(text)) {
		values = append(values, n)
	}
	for _, r := range []*strings.Replacer{strings.NewReplacer(",", ""), strings.NewReplacer(".", "", ",", ".")} {
		if n, err := strconv.ParseFloat(r.Replace(text), 64); err == nil && n != math.Trunc(n) {
			values = append(values, n)
		}
	}
	return values
}

var grouped = regexp.MustCompile(`^\d{1,3}([.,]\d{3})+$`)

func wordValue(w string) float64 { return float64(slices.Index(wordValues, strings.ToLower(w)) + 6) }

func number(v any) (float64, bool) {
	switch v := v.(type) {
	case int:
		return float64(v), true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case float64:
		return v, true
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	}
	return 0, false
}

// brief writes a value of a result as a number or a short text.
func brief(v any) any {
	switch v := v.(type) {
	case nil, bool, int, int32, int64, float64, json.Number:
		return v
	}
	return clip(describeValue(v), maxSummaryCell)
}

func describeValue(v any) string {
	switch v := v.(type) {
	case graph.NodeValue:
		text := func(name string) string { s, _ := v.Props[name].(string); return s }
		switch label := strings.Join(v.Labels, ":"); label {
		case "File":
			return text("path")
		case "Function", "Type":
			return fmt.Sprintf("%s (%s)", text("qualifiedName"), text("file"))
		case "Package":
			return text("name")
		default:
			return label + " " + text("name")
		}
	case []any:
		var parts []string
		for _, item := range v {
			parts = append(parts, describeValue(item))
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		if steps, ok := v["_path"].([]any); ok {
			var parts []string
			for _, step := range steps {
				parts = append(parts, describeValue(step))
			}
			return strings.Join(parts, " ")
		}
		if kind, ok := v["_rel"].(string); ok {
			if v["reversed"] == true {
				return "<-" + kind + "-"
			}
			return "-" + kind + "->"
		}
		return data(v)
	}
	return fmt.Sprint(v)
}
