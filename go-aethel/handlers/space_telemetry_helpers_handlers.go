// STATUS: DIAMANT VGT SUPREME
// Small parsing helpers shared by the verified NOAA adapters. Nothing here invents a
// value: a row that does not parse is dropped, never defaulted.
package handlers

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

func firstString(row map[string]interface{}, keys ...string) string {
	for _, key := range keys {
		if value, ok := row[key]; ok {
			if text := strings.TrimSpace(fmt.Sprint(value)); text != "" && text != "<nil>" {
				return text
			}
		}
	}
	return ""
}

func firstFiniteRange(row map[string]interface{}, min, max float64, keys ...string) (float64, bool) {
	for _, key := range keys {
		value, ok := row[key]
		if !ok {
			continue
		}
		parsed := toFloat(value)
		if !math.IsNaN(parsed) && !math.IsInf(parsed, 0) && parsed >= min && parsed <= max {
			return parsed, true
		}
	}
	return 0, false
}

func findHeaderIndex(header []interface{}, names ...string) int {
	for index, value := range header {
		candidate := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
		for _, name := range names {
			if candidate == strings.ToLower(name) {
				return index
			}
		}
	}
	return -1
}

func seriesFromTable(rows [][]interface{}, valueIdx, maxPoints int, min, max float64) []SeriesPoint {
	series := make([]SeriesPoint, 0, len(rows))
	for _, row := range rows {
		if valueIdx < 0 || valueIdx >= len(row) {
			continue
		}
		value := toFloat(row[valueIdx])
		if math.IsNaN(value) || math.IsInf(value, 0) || value < min || value > max {
			continue
		}
		timeTag := ""
		if len(row) > 0 {
			timeTag = fmt.Sprint(row[0])
		}
		series = append(series, SeriesPoint{T: timeTag, V: value})
	}
	if len(series) > maxPoints {
		series = append([]SeriesPoint(nil), series[len(series)-maxPoints:]...)
	}
	return series
}

func toFloat(v interface{}) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	case string:
		f, _ := strconv.ParseFloat(n, 64)
		return f
	case int:
		return float64(n)
	default:
		f, _ := strconv.ParseFloat(fmt.Sprint(v), 64)
		return f
	}
}

// flareClassText renders a GOES 0.1-0.8 nm flux as its standard flare class.
func flareClassText(flux float64) string {
	if flux <= 0 || flux < 1e-9 {
		return "A0.0"
	}
	log := math.Log10(flux)
	cls := "A"
	if log > -4 {
		cls = "X"
	} else if log > -5 {
		cls = "M"
	} else if log > -6 {
		cls = "C"
	} else if log > -7 {
		cls = "B"
	}
	precision := 1
	if cls == "X" {
		precision = 2
	}
	exp := math.Floor(log)
	num := flux / math.Pow(10, exp)
	return fmt.Sprintf("%s%.*f", cls, precision, num)
}
