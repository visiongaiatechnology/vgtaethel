package osint

// STATUS: DIAMANT VGT SUPREME

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"go-aethel/intelligence"
	"go-aethel/security"
)

func (s *ShadowService) Collect(ctx context.Context, sourceLimit int) (int, error) {
	if sourceLimit < 1 || sourceLimit > 20 {
		sourceLimit = 8
	}
	s.mu.Lock()
	if s.collectionRunning {
		s.mu.Unlock()
		return 0, ErrShadowCollectionRunning
	}
	s.collectionRunning = true
	selected := make([]ShadowSource, 0, sourceLimit)
	if len(s.state.Sources) > 0 {
		for checked := 0; checked < len(s.state.Sources) && len(selected) < sourceLimit; checked++ {
			index := (s.state.SourceCursor + checked) % len(s.state.Sources)
			source := s.state.Sources[index]
			if source.Enabled {
				selected = append(selected, source)
			}
		}
		s.state.SourceCursor = (s.state.SourceCursor + max(1, len(selected))) % len(s.state.Sources)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.collectionRunning = false
		s.mu.Unlock()
	}()
	if len(selected) == 0 {
		return 0, errors.New("no enabled collectable SHADOW sources")
	}
	type result struct {
		source ShadowSource
		events []intelligence.OSINTEvent
		err    error
	}
	results := make(chan result, len(selected))
	semaphore := make(chan struct{}, 5)
	var wait sync.WaitGroup
	for _, source := range selected {
		wait.Add(1)
		go func(src ShadowSource) {
			defer wait.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			var events []intelligence.OSINTEvent
			var err error
			if fault := security.CaptureBackgroundFault("shadow.source."+src.Name, func() {
				var collector FeedCollector
				cfg := OSINTCollectorConfig{Name: src.Name, URL: src.URL, Domain: intelligence.OSINTDomain(src.Domain), Enabled: true, Priority: src.Priority}
				if src.Type == "telegram" {
					collector = NewTelegramCollector(cfg)
				} else if src.Type == "web" {
					collector = NewWebIndexCollector(cfg)
				} else {
					collector = NewRSSCollector(cfg)
				}
				child, cancel := context.WithTimeout(ctx, 18*time.Second)
				defer cancel()
				events, err = collector.Collect(child)
			}); fault != nil {
				err = fault
			}
			results <- result{source: src, events: events, err: err}
		}(source)
	}
	wait.Wait()
	close(results)
	now := time.Now().UTC()
	added := 0
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]bool, len(s.state.Buffer))
	for _, item := range s.state.Buffer {
		seen[item.ID] = true
	}
	for result := range results {
		for index := range s.state.Sources {
			if s.state.Sources[index].ID == result.source.ID {
				s.state.Sources[index].LastFetch = now.Format(time.RFC3339)
				if result.err != nil {
					s.state.Sources[index].LastState = "error"
					s.state.Sources[index].LastError = result.err.Error()
				} else {
					s.state.Sources[index].LastState = "healthy"
					s.state.Sources[index].LastError = ""
				}
			}
		}
		for _, event := range result.events {
			if !isFreshShadowTimestamp(event.Timestamp, now) {
				continue
			}
			if seen[event.ID] {
				continue
			}
			seen[event.ID] = true
			s.state.Buffer = append(s.state.Buffer, ShadowIntelItem{ID: event.ID, SourceID: result.source.ID, SourceName: result.source.Name, Title: event.Title, Summary: event.Summary, URL: event.URL, Domain: result.source.Domain, PublishedAt: event.Timestamp.UTC(), CollectedAt: now})
			added++
		}
	}
	if len(s.state.Buffer) > 5000 {
		s.state.Buffer = append([]ShadowIntelItem(nil), s.state.Buffer[len(s.state.Buffer)-5000:]...)
	}
	s.state.LastCollectAt = now
	return added, s.saveLocked()
}

func (s *ShadowService) PrepareBatch(modelID string) ([]ShadowIntelItem, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.analysisRunning {
		return nil, "", ErrShadowAnalysisRunning
	}
	now := time.Now().UTC()
	pending := make([]ShadowIntelItem, 0, ShadowBatchMax)
	for _, item := range s.state.Buffer {
		if !item.Processed && isFreshShadowItem(item, now) {
			pending = append(pending, item)
		}
	}
	sort.SliceStable(pending, func(i, j int) bool {
		left, right := pending[i].PublishedAt, pending[j].PublishedAt
		if left.IsZero() {
			left = pending[i].CollectedAt
		}
		if right.IsZero() {
			right = pending[j].CollectedAt
		}
		return left.After(right)
	})
	if len(pending) > ShadowBatchMax {
		pending = pending[:ShadowBatchMax]
	}
	if len(pending) < ShadowBatchMin {
		return nil, "", fmt.Errorf("SHADOW requires at least %d pending items", ShadowBatchMin)
	}
	s.analysisRunning = true
	s.analysisModelID = strings.TrimSpace(modelID)
	s.analysisStarted = time.Now().UTC()
	s.lastAnalysisErr = ""
	return pending, s.state.SystemPrompt + "\n\n" + MandatoryShadowV3Contract(), nil
}

// ClearOperationalData atomically removes SHADOW intercepts, dossiers, runtime
// telemetry and autonomy state while preserving the editable source registry,
// encrypted API credentials and doctrine.
func (s *ShadowService) ClearOperationalData() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.analysisRunning {
		return ErrShadowAnalysisRunning
	}
	if s.collectionRunning {
		return ErrShadowCollectionRunning
	}

	previous := s.state
	next := s.state
	next.Sources = append([]ShadowSource(nil), s.state.Sources...)
	for index := range next.Sources {
		next.Sources[index].LastState = ""
		next.Sources[index].LastError = ""
		next.Sources[index].LastFetch = ""
	}
	next.Buffer = nil
	next.Reports = nil
	next.SourceCursor = 0
	next.AutonomyEnabled = false
	next.LastCollectAt = time.Time{}
	s.state = next
	if err := s.saveLocked(); err != nil {
		s.state = previous
		return err
	}
	s.analysisModelID = ""
	s.analysisStarted = time.Time{}
	s.lastAnalysisAt = time.Time{}
	s.lastAnalysisErr = ""
	return nil
}

func (s *ShadowService) AbortBatch() {
	s.mu.Lock()
	s.analysisRunning = false
	s.analysisModelID = ""
	s.analysisStarted = time.Time{}
	s.mu.Unlock()
}

// maxShadowAnalysisAttempts is how many times one batch is offered to the model before
// it is set aside. A refusal is a legitimate outcome — an ungrounded forecast is
// rejected on purpose — but repeating it forever is not: it blocks newer items and
// reports the same condition on every cycle.
const maxShadowAnalysisAttempts = 3

// FailBatch records a refused batch.
//
// After maxShadowAnalysisAttempts consecutive refusals the batch is set aside: its
// items are marked processed with the reason attached, so the pipeline moves on to
// newer intake instead of being pinned to work the model cannot satisfy. The refusal
// reason itself is never discarded — it stays in lastAnalysisErr for the operator.
func (s *ShadowService) FailBatch(items []ShadowIntelItem, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.analysisRunning = false
	s.consecutiveAnalysisFailures++
	if s.consecutiveAnalysisFailures >= maxShadowAnalysisAttempts && len(items) > 0 {
		reason := strings.TrimSpace(s.lastAnalysisErr)
		if reason == "" {
			reason = "the batch was refused without a stated reason"
		}
		setAside := 0
		for index := range s.state.Buffer {
			for _, item := range items {
				if s.state.Buffer[index].ID == item.ID && !s.state.Buffer[index].Processed {
					s.state.Buffer[index].Processed = true
					setAside++
				}
			}
		}
		if setAside > 0 {
			log.Printf("[SHADOW] %d items set aside after %d refusals: %s", setAside, maxShadowAnalysisAttempts, reason)
		}
		s.consecutiveAnalysisFailures = 0
	}
	s.analysisModelID = ""
	s.analysisStarted = time.Time{}
	s.lastAnalysisAt = time.Now().UTC()
	s.lastAnalysisErr = "SHADOW analysis failed"
	if err != nil {
		message := strings.TrimSpace(err.Error())
		if len(message) > 500 {
			message = message[:500]
		}
		if message != "" {
			s.lastAnalysisErr = message
		}
	}
}

func (s *ShadowService) CompleteBatch(items []ShadowIntelItem, report ShadowReport) (ShadowReport, error) {
	if len(items) < ShadowBatchMin || len(items) > ShadowBatchMax {
		return ShadowReport{}, errors.New("invalid SHADOW batch boundary")
	}
	allowed := make(map[string]bool, len(items))
	for _, item := range items {
		allowed[item.ID] = true
	}
	if err := validateShadowReport(&report, allowed); err != nil {
		return ShadowReport{}, err
	}
	report.ID = fmt.Sprintf("shadow-report-%d", time.Now().UTC().UnixNano())
	report.Kind = "batch"
	report.ItemsAnalyzed = len(items)
	report.CreatedAt = time.Now().UTC()
	content, _ := json.Marshal(report)
	sum := sha256.Sum256(content)
	report.ContentSHA256 = hex.EncodeToString(sum[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		s.analysisRunning = false
		s.analysisModelID = ""
		s.analysisStarted = time.Time{}
		// A batch that succeeded proves the pipeline is healthy, so the next refusal
		// starts a fresh streak rather than inheriting an unrelated one.
		s.consecutiveAnalysisFailures = 0
	}()
	previousBuffer := append([]ShadowIntelItem(nil), s.state.Buffer...)
	previousReports := append([]ShadowReport(nil), s.state.Reports...)
	for index := range s.state.Buffer {
		if allowed[s.state.Buffer[index].ID] {
			s.state.Buffer[index].Processed = true
		}
	}
	s.state.Reports = append([]ShadowReport{report}, s.state.Reports...)
	if len(s.state.Reports) > 365 {
		s.state.Reports = s.state.Reports[:365]
	}
	if err := s.saveLocked(); err != nil {
		s.state.Buffer = previousBuffer
		s.state.Reports = previousReports
		return ShadowReport{}, err
	}
	s.lastAnalysisAt = time.Now().UTC()
	s.lastAnalysisErr = ""
	return report, nil
}
