package app

import (
	"errors"
	"sort"
	"strings"
)

type stagedPageResult struct {
	Files      []Stage `json:"files"`
	Count      int     `json:"count"`
	TotalBytes int64   `json:"totalBytes"`
	More       bool    `json:"more"`
	NextAfter  string  `json:"nextAfter,omitempty"`
}

func newerStage(a, b Stage) bool {
	if a.CreatedAt.Equal(b.CreatedAt) {
		return a.ID < b.ID
	}
	return a.CreatedAt.After(b.CreatedAt)
}

// For ordinary UI polling, bound the preview allocation even with thousands
// of selected files. Caller holds app.mu.
func (a *App) stagedPreviewLocked(limit int) ([]Stage, int, int64) {
	out := make([]Stage, 0, limit)
	count := 0
	var total int64
	for _, st := range a.disk.Stages {
		count++
		total += st.Size
		if limit <= 0 {
			continue
		}
		i := sort.Search(len(out), func(i int) bool { return newerStage(st, out[i]) })
		if i >= limit {
			continue
		}
		out = append(out, Stage{})
		copy(out[i+1:], out[i:])
		out[i] = st
		if len(out) > limit {
			out = out[:limit]
		}
	}
	return out, count, total
}
func (a *App) stagedPage(query, after string, limit int) (stagedPageResult, error) {
	if len(query) > 720 || len(after) > 64 {
		return stagedPageResult{}, errors.New("invalid private-copy page request")
	}
	if limit < 1 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	term := strings.ToLower(strings.TrimSpace(query))
	a.mu.Lock()
	defer a.mu.Unlock()
	all := []Stage{}
	var total int64
	for _, st := range a.disk.Stages {
		if term != "" && !strings.Contains(strings.ToLower(st.Path), term) {
			continue
		}
		all = append(all, st)
		total += st.Size
	}
	sort.Slice(all, func(i, j int) bool { return newerStage(all[i], all[j]) })
	start := 0
	if after != "" {
		found := false
		for i, st := range all {
			if st.ID == after {
				start = i + 1
				found = true
				break
			}
		}
		if !found {
			start = 0
		}
	}
	end := start + limit
	if end > len(all) {
		end = len(all)
	}
	out := stagedPageResult{Files: append([]Stage{}, all[start:end]...), Count: len(all), TotalBytes: total, More: end < len(all)}
	if out.More && end > start {
		out.NextAfter = all[end-1].ID
	}
	return out, nil
}
