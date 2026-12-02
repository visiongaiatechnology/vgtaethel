package mailbox

// Thread grouping must be proven by In-Reply-To/Message-ID evidence, never by subject
// similarity: unrelated senders reuse subjects, and a thread is a claim about a conversation.

import (
	"testing"
	"time"
)

func threadMessage(uid uint32, messageID, inReplyTo, subject string, minutes int, unread bool) Message {
	return Message{
		UID:       uid,
		Folder:    "INBOX",
		From:      "sender@example.test",
		Subject:   subject,
		Date:      time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC).Add(time.Duration(minutes) * time.Minute),
		MessageID: messageID,
		InReplyTo: inReplyTo,
		Unread:    unread,
	}
}

func TestGroupThreadsLinksRepliesTransitively(t *testing.T) {
	messages := []Message{
		threadMessage(1, "<root@example>", "", "Rechnung", 0, false),
		threadMessage(2, "<reply1@example>", "<root@example>", "Re: Rechnung", 5, true),
		threadMessage(3, "<reply2@example>", "<reply1@example>", "Re: Rechnung", 9, true),
		threadMessage(4, "<other@example>", "", "Anderes Thema", 12, false),
	}
	threads := GroupThreads(messages)
	if len(threads) != 2 {
		t.Fatalf("grouped %d threads, want 2", len(threads))
	}
	if threads[0].Key != "other@example" {
		t.Fatalf("threads are not newest-first: %+v", threads[0])
	}
	conversation := threads[1]
	if len(conversation.Messages) != 3 {
		t.Fatalf("reply chain has %d messages, want 3", len(conversation.Messages))
	}
	if conversation.Subject != "Re: Rechnung" {
		t.Fatalf("thread subject should come from the newest message: %q", conversation.Subject)
	}
	if conversation.Unread != 2 {
		t.Fatalf("unread count = %d, want 2", conversation.Unread)
	}
	for position := 1; position < len(conversation.Messages); position++ {
		if conversation.Messages[position].Date.Before(conversation.Messages[position-1].Date) {
			t.Fatalf("messages inside a thread are not oldest-first: %+v", conversation.Messages)
		}
	}
}

func TestGroupThreadsDoesNotInventConversations(t *testing.T) {
	messages := []Message{
		threadMessage(1, "<a@example>", "", "AW: Rechnung", 0, false),
		threadMessage(2, "<b@example>", "", "AW: Rechnung", 30, false),
		// A reply whose parent is outside the fetched window stays its own thread.
		threadMessage(3, "<c@example>", "<not-fetched@example>", "AW: Rechnung", 60, false),
	}
	threads := GroupThreads(messages)
	if len(threads) != 3 {
		t.Fatalf("grouped %d threads, want 3 single-message threads (no subject heuristics)", len(threads))
	}
	for _, thread := range threads {
		if len(thread.Messages) != 1 {
			t.Fatalf("a message was merged without reply evidence: %+v", thread)
		}
	}
}

func TestGroupThreadsFallsBackForMessagesWithoutMessageID(t *testing.T) {
	messages := []Message{
		threadMessage(7, "", "", "Ohne Message-ID", 0, true),
		threadMessage(8, "", "", "Noch eine", 5, false),
	}
	threads := GroupThreads(messages)
	if len(threads) != 2 {
		t.Fatalf("messages without Message-ID were merged: %+v", threads)
	}
	if threads[0].Key == "" || threads[1].Key == "" || threads[0].Key == threads[1].Key {
		t.Fatalf("fallback keys are not unique: %q %q", threads[0].Key, threads[1].Key)
	}
	// Threads are newest-first, so the unread flag is checked by uid rather than by position.
	unreadByUID := map[uint32]int{}
	for _, thread := range threads {
		unreadByUID[thread.Messages[0].UID] = thread.Unread
	}
	if unreadByUID[7] != 1 || unreadByUID[8] != 0 {
		t.Fatalf("unread flags were lost: %+v", threads)
	}
}

func TestGroupThreadsEmptyInput(t *testing.T) {
	threads := GroupThreads(nil)
	if threads == nil || len(threads) != 0 {
		t.Fatalf("empty input should return an empty, non-nil slice: %#v", threads)
	}
}
