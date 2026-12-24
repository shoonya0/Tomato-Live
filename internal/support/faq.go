package support

import (
	_ "embed"
	"math"
	"sort"
	"strings"
)

//go:embed faq.md
var faqSource string

// Section is one FAQ chunk, returned to the user verbatim.
type Section struct {
	ID, Title, Body string
	terms           map[string]int
	length          int
}

var faqSections = parseFAQ(faqSource)

func parseFAQ(src string) []Section {
	var out []Section
	for _, part := range strings.Split(src, "\n## ") {
		part = strings.TrimPrefix(strings.TrimSpace(part), "## ")
		head, body, ok := strings.Cut(part, "\n")
		id, title, ok2 := strings.Cut(head, "|")
		if !ok || !ok2 {
			continue
		}
		s := Section{ID: strings.TrimSpace(id), Title: strings.TrimSpace(title), Body: strings.TrimSpace(body), terms: map[string]int{}}
		for _, w := range contentWords(s.Title + " " + s.Body) {
			s.terms[w]++
			s.length++
		}
		out = append(out, s)
	}
	return out
}

func faqByID(id string) (Section, bool) {
	for _, s := range faqSections {
		if s.ID == id {
			return s, true
		}
	}
	return Section{}, false
}

// contentWords lower-cases, drops stop words and trims a plural "s".
func contentWords(text string) []string {
	var out []string
	for _, w := range words(text) {
		if stop[w] || faqStop[w] {
			continue
		}
		w = stem(w)
		out = append(out, w)
	}
	return out
}

// stem trims a plural "s" or a past-tense "ed": enough to match "offers" with
// "offered" on a tiny corpus without a stemming library.
func stem(w string) string {
	switch {
	case len(w) > 5 && strings.HasSuffix(w, "ed"):
		return w[:len(w)-2]
	case len(w) > 3 && strings.HasSuffix(w, "s"):
		return w[:len(w)-1]
	}
	return w
}

var faqStop = set("if", "or", "not", "can", "they", "then", "than", "after", "before", "at", "by", "as", "from",
	"one", "who", "which", "while", "until", "once", "does", "work", "happen", "if", "happens", "long", "much", "many", "who")

// SearchFAQ ranks sections by matched words, then BM25, but decides relevance by word overlap, not
// by score (scores are unstable on a corpus this small): the best section must
// contain at least half of the question's distinct content words, and at least
// two of them unless the question has only one. Otherwise the question is out
// of scope. No model is involved, so this is deterministic.
func SearchFAQ(q string) (Section, bool) {
	qw := map[string]bool{}
	for _, w := range contentWords(q) {
		qw[w] = true
	}
	if len(qw) == 0 {
		return Section{}, false
	}
	const k1, b = 1.2, 0.75
	n := float64(len(faqSections))
	var avg float64
	for _, s := range faqSections {
		avg += float64(s.length)
	}
	avg /= n
	type hit struct {
		s       Section
		score   float64
		matched int
	}
	var hits []hit
	for _, s := range faqSections {
		h := hit{s: s}
		for w := range qw {
			tf := float64(s.terms[w])
			if tf == 0 {
				continue
			}
			h.matched++
			df := 0.0
			for _, o := range faqSections {
				if o.terms[w] > 0 {
					df++
				}
			}
			idf := math.Log(1 + (n-df+0.5)/(df+0.5))
			h.score += idf * tf * (k1 + 1) / (tf + k1*(1-b+b*float64(s.length)/avg))
		}
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].matched != hits[j].matched {
			return hits[i].matched > hits[j].matched
		}
		return hits[i].score > hits[j].score
	})
	best := hits[0]
	need := (len(qw) + 1) / 2
	if len(qw) > 1 && need < 2 {
		need = 2
	}
	if best.matched < need {
		return Section{}, false
	}
	return best.s, true
}
