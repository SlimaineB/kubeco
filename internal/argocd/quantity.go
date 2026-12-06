package argocd

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

func ParseCPU(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	multiplier := 1.0
	switch {
	case strings.HasSuffix(raw, "n"):
		multiplier, raw = 1e-9, strings.TrimSuffix(raw, "n")
	case strings.HasSuffix(raw, "u"):
		multiplier, raw = 1e-6, strings.TrimSuffix(raw, "u")
	case strings.HasSuffix(raw, "m"):
		multiplier, raw = 1e-3, strings.TrimSuffix(raw, "m")
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0
	}
	return value * multiplier
}

func ParseMemory(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	suffixes := []struct {
		suffix string
		factor float64
	}{
		{"Ei", 1 << 60}, {"Pi", 1 << 50}, {"Ti", 1 << 40}, {"Gi", 1 << 30}, {"Mi", 1 << 20}, {"Ki", 1 << 10},
		{"E", 1e18}, {"P", 1e15}, {"T", 1e12}, {"G", 1e9}, {"M", 1e6}, {"K", 1e3}, {"k", 1e3},
	}
	factor := 1.0
	for _, entry := range suffixes {
		if strings.HasSuffix(raw, entry.suffix) {
			factor = entry.factor
			raw = strings.TrimSuffix(raw, entry.suffix)
			break
		}
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0
	}
	return value * factor
}

func FormatCPU(cores float64) string {
	millis := int64(math.Ceil(cores * 1000))
	if millis < 1 {
		millis = 1
	}
	return fmt.Sprintf("%dm", millis)
}

func FormatMemory(bytes float64) string {
	mib := int64(math.Ceil(bytes / (1024 * 1024)))
	if mib < 1 {
		mib = 1
	}
	return fmt.Sprintf("%dMi", mib)
}
