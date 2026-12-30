package app

// Shared representation for local folder comparisons and incoming decisions.

import (
	"context"
	"encoding/json"
	"errors"
	"offlinebridge/internal/syncplan"
	"sort"
	"time"
)

type syncPreview struct {
	BaseRevision  uint64            `json:"-"`
	RevisionBound bool              `json:"-"`
	LocalDigest   string            `json:"-"`
	RemoteDigest  string            `json:"-"`
	BaseDigest    string            `json:"-"`
	ID            string            `json:"planId"`
	ProfileID     string            `json:"profileId"`
	Actions       []syncplan.Action `json:"actions"`
	Local         syncplan.Snapshot `json:"-"`
	Remote        syncplan.Snapshot `json:"-"`
	Base          syncplan.Snapshot `json:"-"`
	Expiry        time.Time         `json:"expiresAt"`
	RemoteGrant   string            `json:"-"`
	FilterDigest  string            `json:"-"`
	OfferID       string            `json:"offerId,omitempty"`
	Incoming      []incomingAction  `json:"incoming,omitempty"`
}

type incomingAction struct {
	OriginalPath    string         `json:"originalPath"`
	Choices         []string       `json:"choices,omitempty"`
	PrimaryExpected *syncplan.File `json:"primaryExpected,omitempty"`
	Resolution      string         `json:"resolution,omitempty"`
	Original        string         `json:"original"`
	Receipt         bool           `json:"alreadyApplied,omitempty"`
	Source          string         `json:"source"`
	Target          string         `json:"target"`
	Kind            string         `json:"kind"`
	Reason          string         `json:"reason"`
	File            syncplan.File  `json:"file"`
	Expected        *syncplan.File `json:"expected,omitempty"`
}

func fileEqual(x, y *syncplan.File) bool {
	if x == nil || y == nil {
		return x == nil && y == nil
	}
	return x.Size == y.Size && x.SHA256 == y.SHA256
}

func getFile(s syncplan.Snapshot, p string) *syncplan.File {
	if f, ok := s[p]; ok {
		return &f
	}
	return nil
}

func skipKind(kind string) bool {
	return kind == "skip" || kind == "keep-deletion" || kind == "keep-local" || kind == "already-applied"
}

func (a *App) opContext() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func encodeBounded(v any) ([]byte, error) {
	b, e := json.Marshal(v)
	if e != nil {
		return nil, e
	}
	if len(b) > maxJSON {
		return nil, errors.New("manifest too large; select a smaller folder")
	}
	return b, nil
}

func sortedProfiles(m map[string]Profile) []Profile {
	p := make([]Profile, 0, len(m))
	for _, x := range m {
		p = append(p, x)
	}
	sort.Slice(p, func(i, j int) bool { return p[i].Name < p[j].Name })
	return p
}
