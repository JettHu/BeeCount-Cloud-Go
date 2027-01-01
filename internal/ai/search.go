package ai

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
)

var terms = regexp.MustCompile("[一-鿿]+|[a-zA-Z0-9_]+")

func trigrams(s string, visit func(string)) {
	r := []rune(strings.ToLower(s))
	for i := 2; i < len(r); i++ {
		visit(string(r[i-2 : i+1]))
	}
}

// Use the same trigram fields and BM25 weights without requiring a custom
// SQLite build or executing the downloaded virtual table.
func (idx *index) keywords(query string) []float64 {
	df := map[string]int{}
	for _, term := range terms.FindAllString(query, -1) {
		trigrams(term, func(t string) { df[t] = 0 })
	}
	if len(df) == 0 {
		return nil
	}
	counts := make([]map[string]int, len(idx.chunks))
	lengths := make([]int, len(counts))
	total := 0
	for i, c := range idx.chunks {
		for j, field := range []string{c.Content, c.Title, c.Section} {
			trigrams(field, func(t string) {
				lengths[i]++
				if _, ok := df[t]; !ok {
					return
				}
				if counts[i] == nil {
					counts[i] = map[string]int{}
				}
				if counts[i][t] == 0 {
					df[t]++
				}
				counts[i][t] += [3]int{1, 5, 4}[j]
			})
		}
		total += lengths[i]
	}
	scores := make([]float64, len(counts))
	for i, hits := range counts {
		for term, n := range hits {
			freq := float64(df[term])
			idf := max(1e-6, math.Log((float64(len(counts))-freq+0.5)/(freq+0.5)))
			scores[i] += idf * 2.2 * float64(n) / (float64(n) + 1.2*(0.25+0.75*float64(lengths[i])*float64(len(counts))/float64(total)))
		}
	}
	return scores
}

func ranked(scores []float64, positive bool, limit int) []int {
	ids := make([]int, 0, len(scores))
	for i, v := range scores {
		if !positive || v > 0 {
			ids = append(ids, i)
		}
	}
	slices.SortFunc(ids, func(i, j int) int {
		return cmp.Or(cmp.Compare(scores[j], scores[i]), cmp.Compare(i, j))
	})
	return ids[:min(len(ids), limit)]
}

func (idx *index) search(query string, v []float64) []chunk {
	dense := make([]float64, len(idx.chunks))
	var norm float64
	for _, x := range v {
		norm = math.Hypot(norm, x)
	}
	if norm > 0 {
		for i, c := range idx.chunks {
			for j, x := range c.vector {
				dense[i] += float64(x) * (v[j] / norm)
			}
		}
	} else {
		dense = nil
	}
	scores := make([]float64, len(idx.chunks))
	fuse := func(ids []int) {
		for rank, i := range ids {
			scores[i] += 1 / float64(61+rank)
		}
	}
	fuse(ranked(dense, false, 12))
	if idx.lexical {
		fuse(ranked(idx.keywords(query), true, 12))
	}
	var result []chunk
	for _, i := range ranked(scores, true, 4) {
		result = append(result, idx.chunks[i])
	}
	return result
}
