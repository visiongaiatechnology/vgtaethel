// STATUS: DIAMANT VGT SUPREME
// Module: go-aethel/mailbox/threads.go
// Purpose: Group mail messages into reply threads using only explicit IMAP evidence.
//
// A thread is the connected component of messages linked by In-Reply-To -> Message-ID inside
// the fetched window. Messages without a link are their own single-message thread: grouping
// by subject would invent conversations ("AW: Rechnung" is used by unrelated senders), and
// the audit's standard is that an inference must be labelled or not made.
//
// A reply whose parent is outside the fetched window stays its own thread as well. The UI can
// therefore show fewer messages per thread than the mailbox really has; it never shows two
// messages as one conversation without evidence.

package mailbox

import (
	"sort"
	"strconv"
	"strings"
	"time"
)

// Thread is one conversation as far as the fetched window proves it.
type Thread struct {
	// Key is stable for the fetched set: the root Message-ID, or "uid:<folder>:<uid>" for a
	// message without a Message-ID.
	Key      string    `json:"key"`
	Subject  string    `json:"subject"`
	Messages []Message `json:"messages"`
	Latest   time.Time `json:"latest"`
	Unread   int       `json:"unread"`
}

// normalizeMessageID strips the angle brackets and surrounding space of a Message-ID so
// In-Reply-To and Message-ID compare equal regardless of formatting.
func normalizeMessageID(value string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(value), "<>"))
}

// GroupThreads groups messages by explicit reply linkage. Input order is preserved for
// messages inside a thread (oldest first) and threads are returned newest-first by Latest.
func GroupThreads(messages []Message) []Thread {
	if len(messages) == 0 {
		return []Thread{}
	}

	index := make(map[string]int, len(messages))
	keys := make([]string, len(messages))
	for position, message := range messages {
		id := normalizeMessageID(message.MessageID)
		if id != "" {
			// A duplicate Message-ID keeps the first occurrence; the second one falls back to
			// its own key below instead of silently merging two different messages.
			if _, exists := index[id]; !exists {
				index[id] = position
			}
			keys[position] = id
		}
		if keys[position] == "" {
			keys[position] = "uid:" + message.Folder + ":" + strconv.FormatUint(uint64(message.UID), 10)
		}
	}

	// Union-find over the fetched messages: a message joins its parent when the parent is in
	// the set. Transitive replies therefore land in the same component as their root.
	parent := make([]int, len(messages))
	for position := range parent {
		parent[position] = position
	}
	union := func(left, right int) {
		leftRoot, rightRoot := findRoot(parent, left), findRoot(parent, right)
		if leftRoot != rightRoot {
			parent[rightRoot] = leftRoot
		}
	}
	for position, message := range messages {
		replyTo := normalizeMessageID(message.InReplyTo)
		if replyTo == "" {
			continue
		}
		if parentPosition, exists := index[replyTo]; exists {
			union(position, parentPosition)
		}
	}

	groups := make(map[int][]int)
	for position := range messages {
		root := findRoot(parent, position)
		groups[root] = append(groups[root], position)
	}

	threads := make([]Thread, 0, len(groups))
	for root, positions := range groups {
		// The thread key is the root's Message-ID when the root is part of this set,
		// otherwise the fallback key of the chosen member.
		sort.Slice(positions, func(left, right int) bool {
			leftMessage, rightMessage := messages[positions[left]], messages[positions[right]]
			if leftMessage.Date.Equal(rightMessage.Date) {
				return leftMessage.UID < rightMessage.UID
			}
			return leftMessage.Date.Before(rightMessage.Date)
		})
		thread := Thread{Key: keys[root], Messages: make([]Message, 0, len(positions))}
		// Prefer the component's true root (no parent inside this set) for the key.
		for _, position := range positions {
			replyTo := normalizeMessageID(messages[position].InReplyTo)
			if _, hasParent := index[replyTo]; replyTo == "" || !hasParent {
				thread.Key = keys[position]
				break
			}
		}
		for _, position := range positions {
			message := messages[position]
			thread.Messages = append(thread.Messages, message)
			if message.Date.After(thread.Latest) {
				thread.Latest = message.Date
			}
			if message.Unread {
				thread.Unread++
			}
		}
		// The newest message names the conversation; fall back to the first subject when the
		// newest one is empty.
		for position := len(thread.Messages) - 1; position >= 0; position-- {
			if subject := strings.TrimSpace(thread.Messages[position].Subject); subject != "" {
				thread.Subject = subject
				break
			}
		}
		threads = append(threads, thread)
	}

	sort.Slice(threads, func(left, right int) bool {
		if threads[left].Latest.Equal(threads[right].Latest) {
			return threads[left].Key < threads[right].Key
		}
		return threads[left].Latest.After(threads[right].Latest)
	})
	return threads
}

// findRoot returns the union-find root of value with path compression. It is a package-level
// function rather than a recursive closure because a closure would need a separate declaration
// before its body can call itself.
func findRoot(parent []int, value int) int {
	for parent[value] != value {
		parent[value] = parent[parent[value]]
		value = parent[value]
	}
	return value
}
