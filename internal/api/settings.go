package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

var labelKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

func (s *Server) handleGetLabelSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.GetLabelSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "label settings query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handleSaveLabelSettings(w http.ResponseWriter, r *http.Request) {
	var req model.LabelSettings
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	settings, err := normalizeLabelSettings(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid label settings", err)
		return
	}
	if err := s.store.SaveLabelSettings(r.Context(), settings); err != nil {
		writeError(w, http.StatusBadGateway, "label settings write failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handleGetExclusionSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.GetExclusionSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "exclusion settings query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handleSaveExclusionSettings(w http.ResponseWriter, r *http.Request) {
	var req model.ExclusionSettings
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	settings, err := normalizeExclusionSettings(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid exclusion settings", err)
		return
	}
	if err := s.store.SaveExclusionSettings(r.Context(), settings); err != nil {
		writeError(w, http.StatusBadGateway, "exclusion settings write failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func normalizeLabelSettings(in model.LabelSettings) (model.LabelSettings, error) {
	out := model.LabelSettings{Hidden: []string{}, Aliases: []model.LabelAlias{}}
	seenHidden := map[string]bool{}
	for _, raw := range in.Hidden {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		if !labelKeyPattern.MatchString(key) {
			return out, fmt.Errorf("invalid label key %q", key)
		}
		if !seenHidden[key] {
			seenHidden[key] = true
			out.Hidden = append(out.Hidden, key)
		}
	}
	seenCanonical := map[string]bool{}
	usedSource := map[string]string{}
	for _, alias := range in.Aliases {
		canonical := strings.TrimSpace(alias.Canonical)
		if !labelKeyPattern.MatchString(canonical) {
			return out, fmt.Errorf("invalid canonical key %q", canonical)
		}
		if seenCanonical[canonical] {
			return out, fmt.Errorf("duplicate alias %q", canonical)
		}
		seenCanonical[canonical] = true
		sources := []string{}
		seenSources := map[string]bool{}
		for _, raw := range alias.Sources {
			source := strings.TrimSpace(raw)
			if source == "" || source == canonical {
				continue
			}
			if !labelKeyPattern.MatchString(source) {
				return out, fmt.Errorf("invalid source key %q", source)
			}
			if seenSources[source] {
				continue
			}
			if other, ok := usedSource[source]; ok {
				return out, fmt.Errorf("label key %q is already merged into %q", source, other)
			}
			seenSources[source] = true
			usedSource[source] = canonical
			sources = append(sources, source)
		}
		if len(sources) == 0 {
			return out, fmt.Errorf("alias %q needs at least one source key", canonical)
		}
		out.Aliases = append(out.Aliases, model.LabelAlias{Canonical: canonical, Sources: sources})
	}
	for _, alias := range out.Aliases {
		for _, source := range alias.Sources {
			if seenCanonical[source] {
				return out, fmt.Errorf("label key %q is both canonical and source", source)
			}
		}
	}
	sort.Strings(out.Hidden)
	return out, nil
}

func normalizeExclusionSettings(in model.ExclusionSettings) (model.ExclusionSettings, error) {
	out := model.ExclusionSettings{Rules: []model.ExclusionRule{}}
	for _, rule := range in.Rules {
		field := strings.TrimSpace(rule.Field)
		switch {
		case field == "cluster", field == "namespace", field == "workload", field == "pod", field == "node":
		case strings.HasPrefix(field, "label:"):
			if !labelKeyPattern.MatchString(strings.TrimPrefix(field, "label:")) {
				return out, fmt.Errorf("invalid label exclusion field %q", field)
			}
		default:
			return out, fmt.Errorf("unsupported exclusion field %q", field)
		}
		values := []string{}
		seen := map[string]bool{}
		for _, raw := range rule.Values {
			value := strings.TrimSpace(raw)
			if value == "" || seen[value] {
				continue
			}
			seen[value] = true
			values = append(values, value)
		}
		if len(values) == 0 {
			continue
		}
		out.Rules = append(out.Rules, model.ExclusionRule{Field: field, Values: values})
	}
	return out, nil
}

func applyExclusions(q *model.CostQuery, settings model.ExclusionSettings) {
	for _, rule := range settings.Rules {
		switch {
		case rule.Field == "cluster":
			q.ExcludeClusters = append(q.ExcludeClusters, rule.Values...)
		case rule.Field == "namespace":
			q.ExcludeNamespaces = append(q.ExcludeNamespaces, rule.Values...)
		case rule.Field == "workload":
			q.ExcludeWorkloads = append(q.ExcludeWorkloads, rule.Values...)
		case rule.Field == "pod":
			q.ExcludePods = append(q.ExcludePods, rule.Values...)
		case rule.Field == "node":
			q.ExcludeNodes = append(q.ExcludeNodes, rule.Values...)
		case strings.HasPrefix(rule.Field, "label:"):
			if q.ExcludeLabels == nil {
				q.ExcludeLabels = map[string][]string{}
			}
			key := strings.TrimPrefix(rule.Field, "label:")
			q.ExcludeLabels[key] = append(q.ExcludeLabels[key], rule.Values...)
		}
	}
}

func filterLabelKeys(keys []model.LabelKeyInfo, settings model.LabelSettings) []model.LabelKeyInfo {
	hidden := make(map[string]bool, len(settings.Hidden))
	for _, key := range settings.Hidden {
		hidden[key] = true
	}
	aliasSource := map[string]string{}
	aliasCanonical := map[string]bool{}
	for _, alias := range settings.Aliases {
		aliasCanonical[alias.Canonical] = true
		for _, source := range alias.Sources {
			if source != alias.Canonical {
				aliasSource[source] = alias.Canonical
			}
		}
	}
	merged := map[string]model.LabelKeyInfo{}
	out := make([]model.LabelKeyInfo, 0, len(keys))
	for _, key := range keys {
		if canonical, ok := aliasSource[key.Key]; ok {
			if hidden[canonical] {
				continue
			}
			acc := merged[canonical]
			acc.Key = canonical
			if key.Pods > acc.Pods {
				acc.Pods = key.Pods
			}
			if key.Cost > acc.Cost {
				acc.Cost = key.Cost
			}
			merged[canonical] = acc
			continue
		}
		if hidden[key.Key] {
			continue
		}
		if aliasCanonical[key.Key] {
			acc := merged[key.Key]
			acc.Key = key.Key
			if key.Pods > acc.Pods {
				acc.Pods = key.Pods
			}
			if key.Cost > acc.Cost {
				acc.Cost = key.Cost
			}
			merged[key.Key] = acc
			continue
		}
		out = append(out, key)
	}
	for _, key := range merged {
		out = append(out, key)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Cost == out[j].Cost {
			return out[i].Key < out[j].Key
		}
		return out[i].Cost > out[j].Cost
	})
	return out
}

func exclusionValues(settings model.ExclusionSettings, field string) []string {
	var values []string
	for _, rule := range settings.Rules {
		if rule.Field == field {
			values = append(values, rule.Values...)
		}
	}
	return values
}

func (s *Server) handleGetSavingsSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.GetSavingsSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "savings settings query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handleSaveSavingsSettings(w http.ResponseWriter, r *http.Request) {
	var req model.SavingsSettings
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	settings, err := normalizeSavingsSettings(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid savings settings", err)
		return
	}
	if err := s.store.SaveSavingsSettings(r.Context(), settings); err != nil {
		writeError(w, http.StatusBadGateway, "savings settings write failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func normalizeSavingsSettings(in model.SavingsSettings) (model.SavingsSettings, error) {
	out := model.DefaultSavingsSettings()
	if in.TargetHeadroomPercent < 0 || in.TargetHeadroomPercent > 1000 {
		return out, fmt.Errorf("target headroom must be between 0 and 1000")
	}
	if in.DeadbandPercent < 0 || in.DeadbandPercent > 100 {
		return out, fmt.Errorf("deadband must be between 0 and 100")
	}
	if in.AbandonedCPUThresholdCores < 0 {
		return out, fmt.Errorf("abandoned CPU threshold must be positive")
	}
	if in.AbandonedRAMThresholdBytes < 0 {
		return out, fmt.Errorf("abandoned RAM threshold must be positive")
	}
	if in.MinMonthlySavings < 0 {
		return out, fmt.Errorf("minimum monthly savings must be positive")
	}
	out.TargetHeadroomPercent = in.TargetHeadroomPercent
	out.DeadbandPercent = in.DeadbandPercent
	out.AbandonedCPUThresholdCores = in.AbandonedCPUThresholdCores
	out.AbandonedRAMThresholdBytes = in.AbandonedRAMThresholdBytes
	out.MonthlyHours = in.MonthlyHours
	if out.MonthlyHours <= 0 {
		out.MonthlyHours = 730
	}
	if out.MonthlyHours > 744 {
		return out, fmt.Errorf("monthly hours must be at most 744")
	}
	out.MinMonthlySavings = in.MinMonthlySavings
	out.UseOperatingHours = in.UseOperatingHours
	days, start, end, timezone, err := normalizeOperatingWindow(in.OperatingDays, in.OperatingStart, in.OperatingEnd, in.OperatingTimezone)
	if err != nil {
		return out, err
	}
	out.OperatingDays = days
	out.OperatingStart = start
	out.OperatingEnd = end
	out.OperatingTimezone = timezone
	if out.UseOperatingHours {
		out.MonthlyHours = out.EffectiveMonthlyHours()
		if out.MonthlyHours <= 0 || out.MonthlyHours > 744 {
			return out, fmt.Errorf("operating hours produce an invalid monthly duration")
		}
	}
	seenID := map[string]bool{}
	stamp := time.Now().UnixNano()
	for i, c := range in.Commitments {
		c.Name = strings.TrimSpace(c.Name)
		c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
		switch c.Provider {
		case "aws", "gcp", "azure", "custom":
		case "":
			c.Provider = "custom"
		default:
			return out, fmt.Errorf("unsupported provider %q", c.Provider)
		}
		c.ScopeType = strings.ToLower(strings.TrimSpace(c.ScopeType))
		c.ScopeValue = strings.TrimSpace(c.ScopeValue)
		switch c.ScopeType {
		case "global":
			c.ScopeValue = ""
		case "cluster", "namespace", "workload", "node":
			if c.ScopeValue == "" {
				return out, fmt.Errorf("commitment %q needs a scope value", c.Name)
			}
		case "label":
			key, value, ok := strings.Cut(c.ScopeValue, "=")
			if !ok || !labelKeyPattern.MatchString(key) || strings.TrimSpace(value) == "" {
				return out, fmt.Errorf("commitment %q label scope must be key=value", c.Name)
			}
			c.ScopeValue = key + "=" + strings.TrimSpace(value)
		default:
			return out, fmt.Errorf("unsupported commitment scope %q", c.ScopeType)
		}
		if c.DiscountPercent <= 0 || c.DiscountPercent > 100 {
			return out, fmt.Errorf("commitment %q discount must be between 0 and 100", c.Name)
		}
		c.DiscountPercent = math.Round(c.DiscountPercent*100) / 100
		if c.StartDate != "" {
			ts, ok := model.ParseCommitmentDate(c.StartDate)
			if !ok {
				return out, fmt.Errorf("commitment %q has an invalid start date", c.Name)
			}
			c.StartDate = ts.Format("2006-01-02")
		}
		if c.EndDate != "" {
			ts, ok := model.ParseCommitmentDate(c.EndDate)
			if !ok {
				return out, fmt.Errorf("commitment %q has an invalid end date", c.Name)
			}
			c.EndDate = ts.Format("2006-01-02")
			if c.StartDate != "" {
				start, _ := model.ParseCommitmentDate(c.StartDate)
				if ts.Before(start) {
					return out, fmt.Errorf("commitment %q ends before it starts", c.Name)
				}
			}
		}
		c.ID = strings.TrimSpace(c.ID)
		if c.ID == "" || seenID[c.ID] {
			c.ID = fmt.Sprintf("commit-%d-%d", stamp, i)
		}
		seenID[c.ID] = true
		if c.Name == "" {
			c.Name = c.Provider + " savings plan"
		}
		out.Commitments = append(out.Commitments, c)
	}
	return out, nil
}
