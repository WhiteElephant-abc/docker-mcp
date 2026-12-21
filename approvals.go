package main

import (
	"strings"
	"sync"
)

type Approvals struct {
	mu sync.Mutex
	m  map[string]struct{}
}

func NewApprovals() *Approvals {
	return &Approvals{m: make(map[string]struct{})}
}

func (a *Approvals) Approve(resolved string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.m[resolved] = struct{}{}
}

func (a *Approvals) Allowed(resolved string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.m[resolved]; ok {
		return true
	}
	for approved := range a.m {
		if strings.HasPrefix(resolved, approved+"/") {
			return true
		}
	}
	return false
}
