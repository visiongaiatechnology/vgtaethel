package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"errors"
	"strings"
)

func validateShadowReport(report *ShadowReport, allowed map[string]bool) error {
	report.ThreatLevel = strings.ToUpper(strings.TrimSpace(report.ThreatLevel))
	if report.ThreatLevel != "LOW" && report.ThreatLevel != "MEDIUM" && report.ThreatLevel != "HIGH" && report.ThreatLevel != "CRITICAL" {
		return errors.New("invalid SHADOW threat level")
	}
	if len([]rune(report.Summary)) < 40 || len([]rune(report.Summary)) > 12000 {
		return errors.New("invalid SHADOW summary")
	}
	for _, section := range []ShadowText{report.Situation, report.CuiBono, report.StrategicReality, report.Divergences, report.ConfirmedVectors} {
		if len([]rune(section)) > 24000 {
			return errors.New("SHADOW report section boundary exceeded")
		}
	}
	if len(report.EvidenceIDs) == 0 {
		return errors.New("SHADOW report requires batch evidence")
	}
	if len(report.EvidenceIDs) > ShadowBatchMax || len(report.Regions) > 160 || len(report.Forecasts) > 80 {
		return errors.New("SHADOW report collection boundary exceeded")
	}
	for _, id := range report.EvidenceIDs {
		if !allowed[id] {
			return errors.New("SHADOW report referenced evidence outside batch")
		}
	}
	for index := range report.Regions {
		region := &report.Regions[index]
		region.RegionID = strings.ToUpper(strings.TrimSpace(region.RegionID))
		region.ConflictLevel = strings.ToUpper(strings.TrimSpace(region.ConflictLevel))
		region.Trend = strings.ToUpper(strings.TrimSpace(region.Trend))
		if region.RegionID == "" || len([]rune(region.RegionID)) > 80 || len([]rune(region.RegionName)) > 160 || len([]rune(region.Assessment)) > 4000 || region.Latitude < -90 || region.Latitude > 90 || region.Longitude < -180 || region.Longitude > 180 || region.SecurityScore < 0 || region.SecurityScore > 100 || region.Confidence < 1 || region.Confidence > 100 {
			return errors.New("invalid SHADOW region assessment")
		}
		if region.ConflictLevel != "STABLE" && region.ConflictLevel != "TENSION" && region.ConflictLevel != "ESCALATION" && region.ConflictLevel != "WAR" {
			return errors.New("invalid SHADOW conflict classification")
		}
		if len(region.EvidenceIDs) == 0 {
			return errors.New("SHADOW region requires evidence")
		}
		for _, id := range region.EvidenceIDs {
			if !allowed[id] {
				return errors.New("SHADOW region referenced evidence outside batch")
			}
		}
	}
	if len(report.ConflictLinks) > 80 {
		return errors.New("SHADOW conflict link boundary exceeded")
	}
	for index := range report.ConflictLinks {
		link := &report.ConflictLinks[index]
		link.AttackerName = strings.TrimSpace(link.AttackerName)
		link.TargetName = strings.TrimSpace(link.TargetName)
		link.Action = strings.ToUpper(strings.TrimSpace(link.Action))
		link.Assessment = ShadowText(strings.TrimSpace(string(link.Assessment)))
		if link.AttackerName == "" || link.TargetName == "" || strings.EqualFold(link.AttackerName, link.TargetName) ||
			len([]rune(link.AttackerName)) > 120 || len([]rune(link.TargetName)) > 120 ||
			link.AttackerLatitude < -90 || link.AttackerLatitude > 90 || link.TargetLatitude < -90 || link.TargetLatitude > 90 ||
			link.AttackerLongitude < -180 || link.AttackerLongitude > 180 || link.TargetLongitude < -180 || link.TargetLongitude > 180 ||
			link.Confidence < 1 || link.Confidence > 100 || len([]rune(link.Assessment)) < 20 || len([]rune(link.Assessment)) > 2000 {
			return errors.New("invalid SHADOW conflict link")
		}
		switch link.Action {
		case "ATTACK", "INVASION", "STRIKE", "BLOCKADE", "OCCUPATION", "PROXY_ATTACK", "CYBER_ATTACK", "MILITARY_SUPPORT":
		default:
			return errors.New("invalid SHADOW conflict action")
		}
		if len(link.EvidenceIDs) == 0 {
			return errors.New("SHADOW conflict link requires evidence")
		}
		for _, id := range link.EvidenceIDs {
			if !allowed[id] {
				return errors.New("SHADOW conflict link referenced evidence outside batch")
			}
		}
	}
	for index := range report.Forecasts {
		forecast := &report.Forecasts[index]
		forecast.Sector = strings.ToUpper(strings.TrimSpace(forecast.Sector))
		forecast.Horizon = strings.TrimSpace(forecast.Horizon)
		forecast.Direction = strings.ToUpper(strings.TrimSpace(forecast.Direction))
		switch forecast.Direction {
		case "BULLISH", "RISING", "POSITIVE":
			forecast.Direction = "UP"
		case "BEARISH", "FALLING", "NEGATIVE":
			forecast.Direction = "DOWN"
		case "NEUTRAL", "UNCHANGED", "FLAT":
			forecast.Direction = "SIDEWAYS"
		case "DE-ESCALATION", "DEESCALATION", "DE_ESCALATION":
			forecast.Direction = "IMPROVEMENT"
		}
		if forecast.Probability < 0 || forecast.Probability > 100 {
			return errors.New("invalid SHADOW forecast probability")
		}
		if len([]rune(forecast.Sector)) > 80 || len([]rune(forecast.Horizon)) > 40 || len([]rune(forecast.Prediction)) < 10 || len([]rune(forecast.Prediction)) > 4000 || len(forecast.Instruments) > 20 {
			return errors.New("invalid SHADOW forecast structure")
		}
		if forecast.Direction != "" && forecast.Direction != "UP" && forecast.Direction != "DOWN" && forecast.Direction != "SIDEWAYS" && forecast.Direction != "VOLATILE" && forecast.Direction != "ESCALATION" && forecast.Direction != "IMPROVEMENT" && forecast.Direction != "STABLE" {
			return errors.New("invalid SHADOW forecast direction")
		}
		if len(forecast.EvidenceIDs) == 0 {
			return errors.New("SHADOW forecast requires evidence")
		}
		for _, id := range forecast.EvidenceIDs {
			if !allowed[id] {
				return errors.New("SHADOW forecast referenced evidence outside batch")
			}
		}
	}
	if len(report.MarketSnapshot) > 32 {
		return errors.New("SHADOW market snapshot boundary exceeded")
	}
	for _, point := range report.MarketSnapshot {
		if !validShadowMarketSymbol(point.Symbol) || point.Price <= 0 || point.ObservedAt.IsZero() || len([]rune(point.Name)) > 120 || len([]rune(point.Source)) > 120 {
			return errors.New("invalid SHADOW market snapshot")
		}
	}
	return nil
}

func validShadowMarketSymbol(symbol string) bool {
	switch strings.ToUpper(strings.TrimSpace(symbol)) {
	case "BTC", "ETH", "GOLD", "BRENT", "WTI", "SP500", "NASDAQ", "DAX", "EURUSD", "GBPUSD", "USDJPY":
		return true
	default:
		return false
	}
}
