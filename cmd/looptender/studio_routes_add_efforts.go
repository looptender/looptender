package main

import (
	"context"
	"slices"
	"sync"
	"time"
)

const (
	studioRouteAddModelsTime = 10 * time.Second
	studioRouteAddModelsKeep = 10 * time.Minute
)

type studioRouteAddEfforts struct {
	Provider string              `json:"provider"`
	Efforts  []string            `json:"efforts"`
	Models   []studioMoveToModel `json:"models,omitempty"`
}

var studioRouteAddListModels = panelProviderModels

type studioRouteAddModelLists struct {
	mu    sync.Mutex
	lists map[string]studioRouteAddModelList
}

type studioRouteAddModelList struct {
	models  []bbModel
	reading bool
	readAt  time.Time
}

func (l *studioRouteAddModelLists) known(provider string, now time.Time) []bbModel {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.lists[provider]
	if !kept.reading && (kept.readAt.IsZero() || now.Sub(kept.readAt) >= studioRouteAddModelsKeep) {
		if l.lists == nil {
			l.lists = map[string]studioRouteAddModelList{}
		}
		kept.reading = true
		l.lists[provider] = kept
		go l.read(provider, now, studioRouteAddListModels)
	}
	return kept.models
}

func (l *studioRouteAddModelLists) read(provider string, now time.Time, list func(context.Context, string) ([]bbModel, error)) {
	ctx, cancel := context.WithTimeout(context.Background(), studioRouteAddModelsTime)
	defer cancel()
	models, err := list(ctx, provider)
	if err != nil {
		models = nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lists[provider] = studioRouteAddModelList{models: models, readAt: now}
}

func studioRouteAddEffortsFor(accounts []studioRouteAddAccount, models func(provider string) []bbModel) []studioRouteAddEfforts {
	out := []studioRouteAddEfforts{}
	for _, a := range accounts {
		if slices.ContainsFunc(out, func(e studioRouteAddEfforts) bool { return e.Provider == a.Provider }) {
			continue
		}
		entry := studioRouteAddEfforts{Provider: a.Provider, Efforts: routeEffortsOffered(a.Provider)}
		for _, m := range models(a.Provider) {
			if len(m.Efforts) == 0 {
				continue
			}
			row := studioMoveToModel{ID: m.Model, Name: m.DisplayName, Default: m.Default, Efforts: []string{}}
			for _, level := range entry.Efforts {
				for _, reported := range m.Efforts {
					if reported.Level == level {
						row.Efforts = append(row.Efforts, level)
						break
					}
				}
			}
			entry.Models = append(entry.Models, row)
		}
		out = append(out, entry)
	}
	return out
}
