package sede

import (
	"net/url"
	"slices"
)

// statusResult is one result of the status query: its rows, and the collect
// link that ends it with the CSV of the certificate.
type statusResult struct {
	rows []Row
	link string // the request URI of the collect link; "" without one
	csv  string // the CSV of the collect link; "" without one
}

func (r statusResult) row(label string) (string, bool) {
	return Page{Rows: r.rows}.Row(label)
}

// statusResults splits the answer of the status query. A result begins with
// the row of its holder, or after the collect link of the result before it,
// and ends with its own collect link. A link whose code does not have the
// shape of a CSV ends a result, and is not kept.
func statusResults(page Page) []statusResult {
	links := collectLinks(page)
	var out []statusResult
	start := 0
	end := func(at int, link, csv string) {
		out = append(out, statusResult{rows: page.Rows[start:at], link: link, csv: csv})
		start = at
	}
	for i := 0; i <= len(page.Rows); i++ {
		for len(links) > 0 && links[0].After == i {
			link, csv := "", ""
			if u, err := url.Parse(links[0].Href); err == nil && csvRe.MatchString(u.Query().Get("CSV")) {
				link, csv = u.RequestURI(), u.Query().Get("CSV")
			}
			end(i, link, csv)
			links = links[1:]
		}
		if i < len(page.Rows) && i > start && fold(page.Rows[i].Label) == fold(RowHolder) {
			end(i, "", "")
		}
	}
	end(len(page.Rows), "", "")
	return out
}

// collectLinks are the links of the page to the collect path, on any host:
// only their request URI is followed, on the Sede.
func collectLinks(page Page) []Link {
	return slices.DeleteFunc(slices.Clone(page.Links), func(l Link) bool {
		u, err := url.Parse(l.Href)
		return err != nil || u.Path != PathCollect
	})
}

// resultOf is the result of the request with this code.
func resultOf(results []statusResult, csv string) (statusResult, bool) {
	i := slices.IndexFunc(results, func(r statusResult) bool {
		code, ok := r.row(RowCSV)
		return ok && csv != "" && code == csv
	})
	if i < 0 {
		return statusResult{}, false
	}
	return results[i], true
}
