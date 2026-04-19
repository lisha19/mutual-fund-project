// Package discovery maps (AMC, category) tuples in scope to concrete mfapi
// scheme codes. It runs on startup and is idempotent — existing rows in the
// schemes table are simply refreshed with the latest name/metadata.
package discovery

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/lisha/mutual-fund-project/internal/client"
	"github.com/lisha/mutual-fund-project/internal/domain"
	"github.com/lisha/mutual-fund-project/internal/storage"
)

type Service struct {
	client  *client.Client
	schemes *storage.SchemesRepo
	logger  zerolog.Logger
}

func New(c *client.Client, schemes *storage.SchemesRepo) *Service {
	return &Service{
		client:  c,
		schemes: schemes,
		logger:  log.With().Str("component", "discovery").Logger(),
	}
}

// Run ensures the schemes table contains exactly one scheme per (AMC, category)
// in scope. If a scheme already exists for a tuple, it is refreshed; otherwise
// we pick a canonical candidate by name heuristics.
func (s *Service) Run(ctx context.Context) error {
	s.logger.Info().Msg("discovery.start")
	list, err := s.client.List(ctx)
	if err != nil {
		return fmt.Errorf("list schemes: %w", err)
	}
	s.logger.Info().Int("total_schemes", len(list)).Msg("discovery.list_loaded")

	categories := []struct {
		cat    domain.Category
		tokens []string
	}{
		{domain.CategoryMidCap, []string{"mid cap", "midcap"}},
		{domain.CategorySmallCap, []string{"small cap", "smallcap"}},
	}

	existing, err := s.schemes.List(ctx, "", "")
	if err != nil {
		return err
	}
	existingByKey := map[string]domain.Scheme{}
	for _, e := range existing {
		existingByKey[key(e.AMC, string(e.Category))] = e
	}

	found := 0
	for _, amc := range domain.TrackedAMCs() {
		for _, cg := range categories {
			candidates := filterCandidates(list, amc.NameSubstrings, cg.tokens)
			if len(candidates) == 0 {
				s.logger.Warn().Str("amc", amc.DisplayName).Str("cat", string(cg.cat)).Msg("discovery.no_candidates")
				continue
			}
			// Prefer an existing pick if it's still in the candidate set (stability).
			var chosen *client.ListEntry
			if prev, ok := existingByKey[key(amc.DisplayName, string(cg.cat))]; ok {
				for i := range candidates {
					if strconv.Itoa(candidates[i].SchemeCode) == prev.Code {
						chosen = &candidates[i]
						break
					}
				}
			}
			if chosen == nil {
				sort.Slice(candidates, func(i, j int) bool {
					if len(candidates[i].SchemeName) != len(candidates[j].SchemeName) {
						return len(candidates[i].SchemeName) < len(candidates[j].SchemeName)
					}
					return candidates[i].SchemeCode < candidates[j].SchemeCode
				})
				chosen = &candidates[0]
			}
			if err := s.refresh(ctx, *chosen, amc.DisplayName, cg.cat); err != nil {
				return err
			}
			found++
		}
	}
	s.logger.Info().Int("schemes_tracked", found).Msg("discovery.done")
	return nil
}

func (s *Service) refresh(ctx context.Context, c client.ListEntry, amcDisplay string, cat domain.Category) error {
	// Confirm via /mf/{code} to pull official fund_house and scheme_category strings.
	nav, err := s.client.NAV(ctx, strconv.Itoa(c.SchemeCode))
	if err != nil {
		return fmt.Errorf("confirm %d: %w", c.SchemeCode, err)
	}
	scheme := domain.Scheme{
		Code:              strconv.Itoa(c.SchemeCode),
		Name:              strings.TrimSpace(c.SchemeName),
		AMC:               amcDisplay,
		Category:          cat,
		SchemeCategoryRaw: nav.Meta.SchemeCategory,
	}
	if err := s.schemes.Upsert(ctx, scheme); err != nil {
		return err
	}
	s.logger.Info().Str("code", scheme.Code).Str("name", scheme.Name).Str("amc", amcDisplay).Str("cat", string(cat)).Msg("discovery.picked")
	return nil
}

// filterCandidates returns schemes whose name contains at least one AMC substring
// AND one category token AND "direct" AND "growth" AND none of the excluded tokens.
func filterCandidates(list []client.ListEntry, amcSubs, catTokens []string) []client.ListEntry {
	excluded := []string{"idcw", "dividend", "regular", "income distribution"}
	out := []client.ListEntry{}
	for _, e := range list {
		name := strings.ToLower(e.SchemeName)
		if !anyContains(name, amcSubs) {
			continue
		}
		if !anyContains(name, catTokens) {
			continue
		}
		if !strings.Contains(name, "direct") {
			continue
		}
		if !strings.Contains(name, "growth") {
			continue
		}
		if anyContains(name, excluded) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func anyContains(hay string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(hay, strings.ToLower(n)) {
			return true
		}
	}
	return false
}

func key(amc, cat string) string { return amc + "\x00" + cat }
