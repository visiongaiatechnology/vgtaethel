// STATUS: DIAMANT VGT SUPREME
package webfetch

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strings"
)

// ═══════════════════════════════════════════════════════════════════════════
// BOUNDED CRAWL
// ═══════════════════════════════════════════════════════════════════════════
//
// Following links is where a fetch capability becomes dangerous: the work is chosen
// by the remote site rather than by the caller, so every ceiling here exists to keep a
// hostile page from deciding how much Aethel does.
//
// Four independent bounds apply, and any one of them stops the crawl:
//
//	pages      how many documents may be retrieved in total
//	depth      how far from the start page the crawl may wander
//	site       whether the crawl may leave the starting host
//	relevance  an optional caller-supplied filter over candidate links
//
// The crawl is breadth-first and sequential. Concurrency would multiply the load a
// single hostile page can direct at a third party, which is exactly the behaviour a
// capability calling itself polite must not have.

// CrawlPolicy bounds a crawl. A zero MaxPages or MaxDepth takes the default; there is
// no "unlimited" setting, because an unbounded crawl is not a policy.
type CrawlPolicy struct {
	// MaxPages is the total retrieval budget, including the start page.
	MaxPages int
	// MaxDepth is how many link hops from the start page may be followed. The start
	// page is depth 0.
	MaxDepth int
	// SameSiteOnly restricts the crawl to the starting hostname. It defaults to true
	// and must be set explicitly to false: leaving one site is a decision, not a
	// default.
	SameSiteOnly bool
	// AllowOffSite disables the same-site restriction. It exists as a separate flag so
	// that turning it on is a visible act in the calling code rather than a zero value.
	AllowOffSite bool
	// LinkFilter, when set, decides whether a candidate link is followed. It receives
	// the resolved absolute URL and the anchor text. A nil filter follows every
	// same-site link, which is why the page and depth budgets matter.
	LinkFilter func(target string, text string) bool
	// Policy is the per-request policy for each retrieval.
	Policy Policy
}

// DefaultCrawlPolicy reads a documentation-sized region of a site: enough for a guide
// and its subpages, small enough to stay a bounded action.
func DefaultCrawlPolicy() CrawlPolicy {
	return CrawlPolicy{
		MaxPages:     8,
		MaxDepth:     2,
		SameSiteOnly: true,
		Policy:       DefaultPolicy(),
	}
}

func (c CrawlPolicy) normalized() CrawlPolicy {
	if c.MaxPages <= 0 {
		c.MaxPages = DefaultCrawlPolicy().MaxPages
	}
	if c.MaxPages > 64 {
		c.MaxPages = 64
	}
	if c.MaxDepth < 0 {
		c.MaxDepth = 0
	}
	if c.MaxDepth > 4 {
		c.MaxDepth = 4
	}
	if c.AllowOffSite {
		c.SameSiteOnly = false
	}
	// SameSiteOnly defaults to true: a policy that forgot to set it stays on the site.
	if !c.AllowOffSite {
		c.SameSiteOnly = true
	}
	return c
}

// CrawlReport is the outcome of a bounded crawl.
type CrawlReport struct {
	Pages []Result `json:"pages"`
	// Failures names the URLs that could not be retrieved, with the reason. A crawl
	// that silently skipped half a site would look complete when it was not.
	Failures []CrawlFailure `json:"failures,omitempty"`
	// Skipped counts links that were seen and deliberately not followed, split by the
	// bound that stopped them. This is what makes a truncated crawl visible.
	Skipped []SkipReason `json:"skipped,omitempty"`
	// Truncated is true when a bound stopped the crawl before the frontier emptied.
	Truncated bool `json:"truncated"`
	// Provenance holds every page that was retrieved, ready to cite.
	Provenance *Provenance `json:"-"`
}

// CrawlFailure records one page that could not be read.
type CrawlFailure struct {
	URL    string `json:"url"`
	Reason string `json:"reason"`
}

// SkipReason records why a link was not followed.
type SkipReason struct {
	URL    string `json:"url"`
	Reason string `json:"reason"`
}

const (
	skipDepth     = "depth ceiling reached"
	skipPages     = "page ceiling reached"
	skipOffSite   = "off site"
	skipFilter    = "filtered by relevance"
	skipDuplicate = "already visited"
	skipInvalid   = "not a retrievable public url"
)

// Crawl retrieves the start URL and follows its links within the policy bounds.
//
// Failures on individual pages do not abort the crawl: a documentation set with one
// broken link is still worth reading. The failure is reported instead, so the caller
// can tell a thin result from a complete one.
func (f *Fetcher) Crawl(ctx context.Context, startURL string, policy CrawlPolicy) (CrawlReport, error) {
	policy = policy.normalized()
	report := CrawlReport{Provenance: NewProvenance()}

	start, err := parsePublicURL(startURL)
	if err != nil {
		return report, err
	}

	type frontierEntry struct {
		url   string
		depth int
	}
	visited := map[string]bool{canonicalURL(start): true}
	frontier := []frontierEntry{{url: start.String(), depth: 0}}

	for len(frontier) > 0 {
		if err := ctx.Err(); err != nil {
			report.Truncated = true
			return report, err
		}
		if len(report.Pages) >= policy.MaxPages {
			for _, pending := range frontier {
				report.Skipped = append(report.Skipped, SkipReason{URL: pending.url, Reason: skipPages})
			}
			report.Truncated = true
			break
		}

		current := frontier[0]
		frontier = frontier[1:]

		result, err := f.Fetch(ctx, current.url)
		if err != nil {
			report.Failures = append(report.Failures, CrawlFailure{URL: current.url, Reason: failureReason(err)})
			continue
		}
		report.Pages = append(report.Pages, result)
		report.Provenance.Record(result, current.depth)

		if current.depth >= policy.MaxDepth {
			for _, link := range result.Document.Links {
				report.Skipped = append(report.Skipped, SkipReason{URL: link.URL, Reason: skipDepth})
			}
			continue
		}

		// Sort candidates so a crawl is reproducible. Without this the visited set
		// depends on map iteration order and two identical crawls disagree.
		candidates := make([]Link, 0, len(result.Document.Links))
		candidates = append(candidates, result.Document.Links...)
		sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].URL < candidates[j].URL })

		for _, link := range candidates {
			target, parseErr := url.Parse(strings.TrimSpace(link.URL))
			if parseErr != nil || target.Hostname() == "" {
				continue
			}
			if policy.SameSiteOnly && !sameSite(start, target) {
				report.Skipped = append(report.Skipped, SkipReason{URL: link.URL, Reason: skipOffSite})
				continue
			}
			if policy.LinkFilter != nil && !policy.LinkFilter(link.URL, link.Text) {
				report.Skipped = append(report.Skipped, SkipReason{URL: link.URL, Reason: skipFilter})
				continue
			}
			key := canonicalURL(target)
			if visited[key] {
				continue
			}
			// Validate before queueing rather than at fetch time, so an unusable link
			// is reported as skipped instead of becoming a failure later.
			if err := validateForCrawl(target); err != nil {
				report.Skipped = append(report.Skipped, SkipReason{URL: link.URL, Reason: skipInvalid})
				continue
			}
			visited[key] = true
			frontier = append(frontier, frontierEntry{url: target.String(), depth: current.depth + 1})
		}
	}

	return report, nil
}

// canonicalURL normalises a URL for the visited set: scheme and host lowercased, the
// fragment dropped, and a trailing slash on an empty path made explicit. Without this
// "https://x/a", "https://x/a#top" and "HTTPS://X/a" are three separate visits.
func canonicalURL(parsed *url.URL) string {
	if parsed == nil {
		return ""
	}
	copyURL := *parsed
	copyURL.Scheme = strings.ToLower(copyURL.Scheme)
	copyURL.Host = strings.ToLower(copyURL.Host)
	copyURL.Fragment = ""
	copyURL.RawFragment = ""
	if copyURL.Path == "" {
		copyURL.Path = "/"
	}
	return copyURL.String()
}

// validateForCrawl applies the same public-URL rule the fetcher will apply, so the
// crawl does not queue work that is certain to be refused.
func validateForCrawl(parsed *url.URL) error {
	if parsed == nil {
		return errors.New("webfetch: empty target")
	}
	_, err := parsePublicURL(parsed.String())
	return err
}

// failureReason maps an error to a short, non-disclosing reason. The transport's own
// messages contain hostnames and resolved addresses, which must not be handed back.
func failureReason(err error) string {
	switch {
	case errors.Is(err, ErrNotPublicURL):
		return "refused: not a public https address"
	case errors.Is(err, ErrResponseTooLarge):
		return "refused: response exceeds the size ceiling"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return "unavailable"
	}
}
