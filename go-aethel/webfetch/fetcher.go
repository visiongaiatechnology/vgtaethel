// STATUS: DIAMANT VGT SUPREME
package webfetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"go-aethel/osint"
	"go-aethel/security"
)

// ═══════════════════════════════════════════════════════════════════════════
// WEB FETCH — bounded, auditable retrieval of public URLs
// ═══════════════════════════════════════════════════════════════════════════
//
// This is a capability, not a shell command. It cannot reach the local network, it
// cannot run unbounded, and every retrieval is recorded with its origin so an answer
// built from it can name where each fact came from.
//
// The transport is deliberately not written here. osint.NewSafePublicHTTPClient
// already implements the part that matters and is hard to get right a second time:
//
//   - every resolved address is checked against the blocked ranges before a socket
//     opens, and the client dials the exact address that passed the check, which
//     closes the DNS-rebinding window between validation and connect
//   - every redirect target is re-validated, so a public host cannot bounce the
//     request into the private network after the first check succeeds
//   - redirects are capped
//
// Reimplementing that here would produce a second, weaker copy. This package adds the
// operator-facing policy on top: how large a response may be, how many pages may be
// visited, how deep a crawl may go, and what is recorded afterwards.

const (
	// fetchUserAgent identifies AETHEL while remaining acceptable to the WAFs in front
	// of ordinary websites. The OSINT collectors learned this the hard way: a literal
	// product identifier such as "VGT-AETHEL/1.0" is refused with HTTP 406 by several
	// public frontends regardless of the Accept header, so the browser-compatible form
	// is used deliberately here rather than by imitation.
	fetchUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 VGT-AETHEL/2.0"

	// fetchAccept asks for the document formats this package can actually parse. It
	// does not include images or archives: a caller that wanted bytes would not be
	// asking for extracted text.
	fetchAccept = "text/html,application/xhtml+xml,application/json,application/xml,text/xml,application/rss+xml,application/atom+xml,text/plain;q=0.9,*/*;q=0.5"
)

// Policy bounds a single retrieval. Every field has a working default; a zero value
// takes the default rather than meaning "unlimited", because an unbounded default is
// how a fetch capability becomes an outage.
type Policy struct {
	// MaxBytes is the largest response body accepted, measured on the stream.
	MaxBytes int64
	// Timeout bounds the whole request including redirects.
	Timeout time.Duration
	// MaxRedirects is the redirect budget. Each hop is re-validated by the client.
	MaxRedirects int
	// Extract bounds the parsing step.
	Extract Bounds
}

// DefaultPolicy is the ceiling set for an operator-initiated fetch: large enough for a
// long documentation page, small enough that a hostile server cannot exhaust memory.
func DefaultPolicy() Policy {
	return Policy{
		MaxBytes:     5 << 20,
		Timeout:      20 * time.Second,
		MaxRedirects: 5,
		Extract: Bounds{
			MaxTextRunes: 200000,
			MaxLinks:     500,
			MaxTables:    20,
			MaxTableRows: 200,
			MaxTableCols: 30,
			MaxFeedItems: 100,
			MaxMetadata:  80,
			MaxJSONDepth: 32,
		},
	}
}

func (p Policy) normalized() Policy {
	defaults := DefaultPolicy()
	if p.MaxBytes <= 0 {
		p.MaxBytes = defaults.MaxBytes
	}
	if p.Timeout <= 0 {
		p.Timeout = defaults.Timeout
	}
	if p.MaxRedirects <= 0 {
		p.MaxRedirects = defaults.MaxRedirects
	}
	// The extractor applies its own defaults for zero fields, so they are passed
	// through rather than overwritten here.
	return p
}

// Result is one retrieval, with everything needed to cite it.
type Result struct {
	// RequestedURL is what the caller asked for; URL is where the request ended up.
	// The two differ whenever a redirect was followed, and a citation must use URL.
	RequestedURL string    `json:"requested_url"`
	URL          string    `json:"url"`
	StatusCode   int       `json:"status_code"`
	ContentType  string    `json:"content_type,omitempty"`
	Bytes        int       `json:"bytes"`
	FetchedAt    time.Time `json:"fetched_at"`
	// RedirectChain records each hop, so an unexplained final URL is explainable.
	RedirectChain []string `json:"redirect_chain,omitempty"`
	Document      Document `json:"document"`
	// ContentHash is the SHA-256 of the received bytes. It is what makes a stored
	// source verifiable later: the same URL can serve different content, and only the
	// hash distinguishes "the page changed" from "we misread it".
	ContentHash string `json:"content_hash"`
	// NeedsBrowser reports that the response was HTML but carried effectively no
	// visible text while shipping scripts, which is the signature of a page rendered
	// client-side. The caller may then fall back to the existing browser. It is a
	// report, not an automatic action: silently escalating to a full browser would
	// make this capability far more expensive than the caller asked for.
	NeedsBrowser bool `json:"needs_browser,omitempty"`
}

// Fetcher performs bounded retrievals under one policy.
type Fetcher struct {
	policy Policy
	client *http.Client
}

// NewFetcher builds a fetcher. The transport is the shared safe client, configured
// with this policy's timeout and redirect budget so the two cannot disagree.
func NewFetcher(policy Policy) *Fetcher {
	policy = policy.normalized()
	return &Fetcher{
		policy: policy,
		client: osint.NewSafePublicHTTPClient(osint.PublicClientOptions{
			MaxRedirects: policy.MaxRedirects,
			Timeout:      policy.Timeout,
		}),
	}
}

// ErrNotPublicURL is returned when a caller supplies a URL this capability must not
// retrieve. It is a typed sentinel so a caller can distinguish "we refused this" from
// "the network failed", which matters because the first is a policy decision and the
// second is worth retrying.
var ErrNotPublicURL = errors.New("webfetch: url is not a public https address")

// ErrResponseTooLarge is returned when a body exceeds the policy ceiling. The response
// is abandoned mid-stream rather than read and then rejected.
var ErrResponseTooLarge = errors.New("webfetch: response exceeds the size ceiling")

// Fetch retrieves one URL and extracts its content.
//
// The URL is validated before the request, and the transport re-validates every
// redirect target, so a public URL cannot be used to reach the local network either
// directly or by bouncing.
func (f *Fetcher) Fetch(ctx context.Context, rawURL string) (Result, error) {
	target := strings.TrimSpace(rawURL)
	// The URL boundary is the canonical security validator shared with the OSINT
	// collectors and the browser. The transport re-validates every redirect target and
	// every resolved address against the same boundary before a socket opens.
	if err := security.ValidatePublicHTTPSURL(target); err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrNotPublicURL, err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Result{}, fmt.Errorf("%w: request could not be constructed", ErrNotPublicURL)
	}
	request.Header.Set("User-Agent", fetchUserAgent)
	request.Header.Set("Accept", fetchAccept)
	request.Header.Set("Accept-Language", "de-DE,de;q=0.9,en;q=0.8")

	response, err := f.client.Do(request)
	if err != nil {
		// The transport's own errors name hosts and addresses, which must not reach a
		// caller verbatim. The refusal reason is recovered from the sentinel instead.
		return Result{}, errors.New("webfetch: source is unavailable or refused the request")
	}
	defer func() {
		// Drain a bounded remainder so the connection can be reused, then close.
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		_ = response.Body.Close()
	}()

	result := Result{
		RequestedURL:  target,
		URL:           response.Request.URL.String(),
		StatusCode:    response.StatusCode,
		ContentType:   response.Header.Get("Content-Type"),
		FetchedAt:     time.Now().UTC(),
		RedirectChain: redirectChain(response),
	}

	// Read one byte past the ceiling so an oversized body is detectable without
	// reading the whole thing.
	limited := io.LimitReader(response.Body, f.policy.MaxBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return result, errors.New("webfetch: response could not be read")
	}
	if int64(len(body)) > f.policy.MaxBytes {
		return result, ErrResponseTooLarge
	}
	result.Bytes = len(body)
	sum := sha256.Sum256(body)
	result.ContentHash = hex.EncodeToString(sum[:])

	if response.StatusCode < 200 || response.StatusCode > 299 {
		// The body of an error response is not content. It is returned as a classified
		// failure so a caller does not analyse a 404 page as if it were the document.
		return result, fmt.Errorf("webfetch: source answered HTTP %d", response.StatusCode)
	}

	document, err := Extract(body, result.ContentType, f.policy.Extract)
	if err != nil {
		return result, fmt.Errorf("webfetch: response could not be parsed: %w", err)
	}
	result.Document = document

	if document.Kind == KindHTML {
		result.NeedsBrowser = looksClientRendered(body, document)
	}
	return result, nil
}

// looksClientRendered reports whether an HTML document has no usable text but does
// ship scripts, which is the observable signature of a client-rendered page.
//
// The thresholds are deliberately crude and conservative. This decides whether to
// *suggest* an expensive fallback, so a false negative costs a failed read while a
// false positive costs a browser launch on a page that would have worked.
func looksClientRendered(body []byte, document Document) bool {
	if len([]rune(strings.TrimSpace(document.Text))) > 200 {
		return false
	}
	// A short page with no scripts is not client-rendered; it is simply short.
	lowered := strings.ToLower(string(body))
	scriptCount := strings.Count(lowered, "<script")
	return scriptCount >= 3
}

// redirectChain records the hops the transport took, oldest first, so a final URL
// that differs from the requested one is explainable rather than mysterious.
//
// Go does not hand back a list of visited requests. It links them instead: the final
// request carries the response that redirected to it, and that response carries its
// own request. The chain is therefore walked backwards and reversed.
func redirectChain(response *http.Response) []string {
	if response == nil || response.Request == nil {
		return nil
	}
	chain := make([]string, 0, 4)
	for request := response.Request; request != nil; {
		if request.URL != nil {
			chain = append(chain, request.URL.String())
		}
		// The chain is bounded independently of the client policy: this only ever
		// describes what happened, so a longer history than the policy allows would
		// mean the policy was bypassed and the record should not grow to prove it.
		if len(chain) > 16 || request.Response == nil {
			break
		}
		request = request.Response.Request
	}
	if len(chain) <= 1 {
		// A single entry is the request itself, which is not a redirect.
		return nil
	}
	// Reverse into chronological order.
	for left, right := 0, len(chain)-1; left < right; left, right = left+1, right-1 {
		chain[left], chain[right] = chain[right], chain[left]
	}
	return chain
}

// ═══════════════════════════════════════════════════════════════════════════
// PROVENANCE
// ═══════════════════════════════════════════════════════════════════════════

// Source is a retrieved document recorded for citation.
type Source struct {
	URL         string    `json:"url"`
	Requested   string    `json:"requested_url"`
	Title       string    `json:"title,omitempty"`
	SiteName    string    `json:"site_name,omitempty"`
	Kind        string    `json:"kind"`
	StatusCode  int       `json:"status_code"`
	Bytes       int       `json:"bytes"`
	ContentHash string    `json:"content_hash"`
	FetchedAt   time.Time `json:"fetched_at"`
	Depth       int       `json:"depth"`
	// TextPreview keeps the beginning of the extracted text so a stored source remains
	// useful after the page changes or disappears. It is bounded because provenance
	// must not become a second copy of the internet.
	TextPreview string `json:"text_preview,omitempty"`
}

const provenancePreviewRunes = 400

// Provenance records which sources a piece of work was built from.
//
// It is keyed by final URL: two requests that landed on the same page after different
// redirects are the same source, and recording them twice would overstate how many
// independent sources an answer rests on.
type Provenance struct {
	mu      sync.Mutex
	order   []string
	sources map[string]Source
}

// NewProvenance creates an empty record.
func NewProvenance() *Provenance {
	return &Provenance{sources: make(map[string]Source)}
}

// Record stores a retrieval. Re-recording the same URL keeps the first retrieval time
// and depth, because the point of the record is where the material first came from.
func (p *Provenance) Record(result Result, depth int) {
	if p == nil || strings.TrimSpace(result.URL) == "" {
		return
	}
	preview := []rune(strings.TrimSpace(result.Document.Text))
	if len(preview) > provenancePreviewRunes {
		preview = preview[:provenancePreviewRunes]
	}
	source := Source{
		URL:         result.URL,
		Requested:   result.RequestedURL,
		Title:       result.Document.Title,
		SiteName:    result.Document.SiteName,
		Kind:        string(result.Document.Kind),
		StatusCode:  result.StatusCode,
		Bytes:       result.Bytes,
		ContentHash: result.ContentHash,
		FetchedAt:   result.FetchedAt,
		Depth:       depth,
		TextPreview: string(preview),
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if _, exists := p.sources[result.URL]; exists {
		return
	}
	p.sources[result.URL] = source
	p.order = append(p.order, result.URL)
}

// Sources returns the recorded sources in retrieval order. The slice is a copy; the
// caller cannot mutate the record.
func (p *Provenance) Sources() []Source {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]Source, 0, len(p.order))
	for _, key := range p.order {
		out = append(out, p.sources[key])
	}
	return out
}

// Len reports how many distinct sources were recorded.
func (p *Provenance) Len() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.order)
}

// Citation renders the record as a compact list a model can include in an answer, so
// a claim can be traced back to the page it came from.
func (p *Provenance) Citation() string {
	sources := p.Sources()
	if len(sources) == 0 {
		return ""
	}
	var builder strings.Builder
	builder.WriteString("Quellen:\n")
	for index, source := range sources {
		title := strings.TrimSpace(source.Title)
		if title == "" {
			title = source.URL
		}
		fmt.Fprintf(&builder, "[%d] %s — %s (%s, %d Bytes, %s)\n",
			index+1, title, source.URL, source.Kind, source.Bytes,
			source.FetchedAt.Format("2006-01-02 15:04"))
	}
	return builder.String()
}

// sameSite reports whether candidate belongs to the same registrable site as base.
//
// The comparison is on hostname, with a leading "www." normalised away. It is
// deliberately not a public-suffix comparison: modelling the public suffix list here
// would be a large amount of data to maintain for a bound that only needs to be
// conservative. Comparing hostnames is stricter than comparing suffixes, so a crawl
// stays on one host rather than wandering across a whole domain.
func sameSite(base, candidate *url.URL) bool {
	if base == nil || candidate == nil {
		return false
	}
	normalize := func(host string) string {
		host = strings.ToLower(host)
		return strings.TrimPrefix(host, "www.")
	}
	return normalize(base.Hostname()) == normalize(candidate.Hostname())
}

// parsePublicURL validates and parses in one step for callers that need the parts.
func parsePublicURL(raw string) (*url.URL, error) {
	if err := security.ValidatePublicHTTPSURL(raw); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotPublicURL, err)
	}
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: url could not be parsed", ErrNotPublicURL)
	}
	return parsed, nil
}

// contentTypeMediaType extracts the media type without parameters. Kept here so the
// fetcher and the crawler classify responses identically.
func contentTypeMediaType(header string) string {
	mediaType, _, err := mime.ParseMediaType(header)
	if err != nil {
		return ""
	}
	return strings.ToLower(mediaType)
}
