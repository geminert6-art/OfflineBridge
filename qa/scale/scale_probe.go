package main

import (
	"context"
	"encoding/json"
	"flag"
	"offlinebridge/internal/syncplan"
	"os"
	"time"
)

type row struct {
	Files int     `json:"files"`
	Bytes int64   `json:"bytesHashed"`
	MS    float64 `json:"contentScanMS"`
	Meta  float64 `json:"metadataStampMS"`
}

func ms(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }
func scan(root string, f syncplan.ExclusionSet) (syncplan.Snapshot, row, error) {
	var r row
	ctx := context.Background()
	id, e := syncplan.DirectoryIdentity(root)
	if e != nil {
		return nil, r, e
	}
	t := time.Now()
	s, e := syncplan.ScanBound(ctx, root, id, syncplan.ScanOptions{Exclusions: f, Progress: func(p syncplan.Progress) { r.Bytes = p.Bytes }})
	r.MS = ms(t)
	if e != nil {
		return nil, r, e
	}
	r.Files = len(s)
	t = time.Now()
	_, e = syncplan.MetadataFingerprintBound(ctx, root, id, f)
	r.Meta = ms(t)
	return s, r, e
}
func main() {
	left := flag.String("left", "", "synthetic left")
	right := flag.String("right", "", "synthetic right")
	basePath := flag.String("baseline", "", "optional synthetic checkpoint")
	flag.Parse()
	f, e := syncplan.CompileExclusions([]string{".git", "node_modules", "Private/credentials.env"})
	if e != nil {
		panic(e)
	}
	a, ar, e := scan(*left, f)
	if e != nil {
		panic(e)
	}
	b, br, e := scan(*right, f)
	if e != nil {
		panic(e)
	}
	base := syncplan.Snapshot{}
	if *basePath != "" {
		base, e = syncplan.LoadCheckpoint(*basePath)
		if e != nil {
			panic(e)
		}
	}
	t := time.Now()
	acts, e := syncplan.Plan(base, a, b)
	if e != nil {
		panic(e)
	}
	elapsed := ms(t)
	counts := map[string]int{}
	for _, act := range acts {
		counts[act.Kind]++
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"Left": ar, "Right": br, "baseFiles": len(base), "planMS": elapsed, "planKinds": counts})
}
