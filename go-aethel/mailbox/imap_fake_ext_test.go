package mailbox

// Test-only IMAP extension surface for the folder tests in imap_folder_move_test.go.
//
// imap_loopback_helper_test.go owns the connection lifecycle and the original
// protocol handlers; this file adds the mutable folder state and the two commands
// that the real Service methods under test use:
//
//	CREATE <mailbox>          Service.CreateFolder        (RFC 3501)
//	UID MOVE <uid-set> <dest> Service.MoveMessage         (RFC 6851, MOVE capability)
//
// The fake advertises MOVE in its CAPABILITY response, so the real go-imap v1.2.1
// client sends the UID MOVE extension instead of its COPY/STORE/EXPUNGE fallback.
// Every accepted and rejected attempt is recorded server-side; the tests assert on
// that evidence plus the folder contents, not on the client's own return values.
// UID MOVE keeps the source UID on the destination message here: a fixture
// simplification, not a claim about provider UID assignment.
import (
	"bufio"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type loopbackCreateAttempt struct {
	name     string
	accepted bool
}

type loopbackMoveAttempt struct {
	selected string
	uidSet   string
	uids     []uint32
	dest     string
	code     string
	accepted bool
}

// loopbackIMAPMailState is the single source of truth for folder contents. The
// folders seeded from loopbackFolders start empty except INBOX, which starts with
// the fixture from loopbackInbox().
type loopbackIMAPMailState struct {
	mu      sync.Mutex
	folders map[string][]loopbackMail
	order   []string
	creates []loopbackCreateAttempt
	moves   []loopbackMoveAttempt
}

func newLoopbackIMAPMailState(inbox []loopbackMail, folders []string) *loopbackIMAPMailState {
	state := &loopbackIMAPMailState{folders: map[string][]loopbackMail{}}
	for _, folder := range folders {
		state.folders[folder] = []loopbackMail{}
		state.order = append(state.order, folder)
	}
	state.folders["INBOX"] = append([]loopbackMail(nil), inbox...)
	return state
}

func (st *loopbackIMAPMailState) folderExists(name string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	_, exists := st.folders[name]
	return exists
}

func (st *loopbackIMAPMailState) folderNames() []string {
	st.mu.Lock()
	defer st.mu.Unlock()
	names := append([]string(nil), st.order...)
	sort.Strings(names)
	return names
}

func (st *loopbackIMAPMailState) messageCount(name string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return len(st.folders[name])
}

func (st *loopbackIMAPMailState) messageAt(name string, sequence uint32) (loopbackMail, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	messages := st.folders[name]
	if sequence == 0 || int(sequence) > len(messages) {
		return loopbackMail{}, false
	}
	return messages[sequence-1], true
}

func (st *loopbackIMAPMailState) folderMessages(name string) []loopbackMail {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]loopbackMail(nil), st.folders[name]...)
}

func (st *loopbackIMAPMailState) hasMessage(folder string, uid uint32) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, mail := range st.folders[folder] {
		if mail.uid == uid {
			return true
		}
	}
	return false
}

// create records the attempt and returns whether the mailbox was created.
func (st *loopbackIMAPMailState) create(name string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	accepted := false
	if _, exists := st.folders[name]; !exists {
		st.folders[name] = []loopbackMail{}
		st.order = append(st.order, name)
		accepted = true
	}
	st.creates = append(st.creates, loopbackCreateAttempt{name: name, accepted: accepted})
	return accepted
}

// move records the attempt and, when it succeeds, moves the UID-selected messages
// from the selected folder to the destination. A failed attempt changes nothing.
func (st *loopbackIMAPMailState) move(source, dest, uidSet string, uids []uint32) (bool, string, string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	attempt := loopbackMoveAttempt{selected: source, dest: dest, uidSet: uidSet, uids: append([]uint32(nil), uids...)}
	reject := func(code, detail string) (bool, string, string) {
		attempt.code = code
		st.moves = append(st.moves, attempt)
		return false, code, detail
	}
	sourceMessages, sourceExists := st.folders[source]
	if !sourceExists {
		return reject("NONEXISTENT", "no such source mailbox")
	}
	if _, destExists := st.folders[dest]; !destExists {
		return reject("TRYCREATE", "destination mailbox does not exist")
	}
	if source == dest {
		return reject("CANNOT", "destination is the selected mailbox")
	}
	wanted := make(map[uint32]bool, len(uids))
	for _, uid := range uids {
		wanted[uid] = true
	}
	found := make(map[uint32]bool, len(uids))
	for _, mail := range sourceMessages {
		if wanted[mail.uid] {
			found[mail.uid] = true
		}
	}
	if len(found) != len(wanted) {
		return reject("NONEXISTENT", "no such message")
	}
	remaining := make([]loopbackMail, 0, len(sourceMessages))
	moved := make([]loopbackMail, 0, len(uids))
	for _, mail := range sourceMessages {
		if wanted[mail.uid] {
			moved = append(moved, mail)
			continue
		}
		remaining = append(remaining, mail)
	}
	st.folders[source] = remaining
	st.folders[dest] = append(st.folders[dest], moved...)
	attempt.accepted = true
	st.moves = append(st.moves, attempt)
	return true, "", ""
}

func (st *loopbackIMAPMailState) createAttempts() []loopbackCreateAttempt {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]loopbackCreateAttempt(nil), st.creates...)
}

func (st *loopbackIMAPMailState) moveAttempts() []loopbackMoveAttempt {
	st.mu.Lock()
	defer st.mu.Unlock()
	return append([]loopbackMoveAttempt(nil), st.moves...)
}

func (s *loopbackIMAPServer) acceptedConnections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepts
}

func (s *loopbackIMAPServer) folderExists(name string) bool { return s.state.folderExists(name) }

func (s *loopbackIMAPServer) folderNames() []string { return s.state.folderNames() }

func (s *loopbackIMAPServer) folderMessages(name string) []loopbackMail {
	return s.state.folderMessages(name)
}

func (s *loopbackIMAPServer) hasMessage(folder string, uid uint32) bool {
	return s.state.hasMessage(folder, uid)
}

func (s *loopbackIMAPServer) createAttempts() []loopbackCreateAttempt {
	return s.state.createAttempts()
}

func (s *loopbackIMAPServer) moveAttempts() []loopbackMoveAttempt {
	return s.state.moveAttempts()
}

// handleCreate answers CREATE <mailbox>. INBOX and existing mailboxes are a tagged
// NO; a malformed command is BAD, never OK.
func (s *loopbackIMAPServer) handleCreate(writer *bufio.Writer, tag, arguments string, state *loopbackIMAPState) {
	if *state == loopbackNotAuthenticated {
		fmt.Fprintf(writer, "%s BAD CREATE is not permitted before LOGIN\r\n", tag)
		return
	}
	tokens, ok := loopbackTokenize(arguments)
	if !ok || len(tokens) != 1 {
		fmt.Fprintf(writer, "%s BAD CREATE requires exactly one mailbox name\r\n", tag)
		return
	}
	name := tokens[0]
	if name == "" || strings.ContainsAny(name, "\x00\r\n") {
		fmt.Fprintf(writer, "%s BAD invalid mailbox name\r\n", tag)
		return
	}
	if strings.EqualFold(name, "INBOX") {
		fmt.Fprintf(writer, "%s NO [ALREADYEXISTS] INBOX always exists\r\n", tag)
		return
	}
	if !s.state.create(name) {
		fmt.Fprintf(writer, "%s NO [ALREADYEXISTS] mailbox %s already exists\r\n", tag, strconv.Quote(name))
		return
	}
	fmt.Fprintf(writer, "%s OK CREATE completed\r\n", tag)
}

// handleUid handles the UID subcommands the production client can send. Only MOVE
// is implemented; every other UID form is BAD so a fallback path cannot slip
// through silently.
func (s *loopbackIMAPServer) handleUid(writer *bufio.Writer, tag, arguments string, state *loopbackIMAPState, selected *string) {
	space := strings.IndexByte(arguments, ' ')
	if space <= 0 {
		fmt.Fprintf(writer, "%s BAD UID requires a subcommand\r\n", tag)
		return
	}
	subcommand, rest := strings.ToUpper(arguments[:space]), strings.TrimSpace(arguments[space+1:])
	if subcommand != "MOVE" {
		fmt.Fprintf(writer, "%s BAD UID %s is not implemented by the loopback fake server\r\n", tag, subcommand)
		return
	}
	if *state != loopbackSelected {
		fmt.Fprintf(writer, "%s BAD UID MOVE requires a selected mailbox\r\n", tag)
		return
	}
	tokens, ok := loopbackTokenize(rest)
	if !ok || len(tokens) != 2 {
		fmt.Fprintf(writer, "%s BAD UID MOVE requires a UID set and a destination mailbox\r\n", tag)
		return
	}
	uids, ok := loopbackUIDSet(tokens[0], uint32(s.state.messageCount(*selected)))
	if !ok {
		fmt.Fprintf(writer, "%s BAD invalid UID set %s\r\n", tag, strconv.Quote(tokens[0]))
		return
	}
	accepted, code, detail := s.state.move(*selected, tokens[1], tokens[0], uids)
	if !accepted {
		fmt.Fprintf(writer, "%s NO [%s] %s\r\n", tag, code, detail)
		return
	}
	fmt.Fprintf(writer, "%s OK MOVE completed\r\n", tag)
}

// loopbackUIDSet parses a UID set without clamping it to the mailbox size: an
// out-of-range UID must reach the move handler and be rejected with NO
// [NONEXISTENT], exactly what a real server does, instead of a syntax BAD. "*"
// resolves to the highest existing UID. The expansion is bounded so a malicious
// range cannot allocate without limit.
func loopbackUIDSet(specification string, highest uint32) ([]uint32, bool) {
	uids := make([]uint32, 0, 4)
	for _, part := range strings.Split(specification, ",") {
		firstText, lastText, ranged := strings.Cut(part, ":")
		first, ok := loopbackUIDValue(firstText, highest)
		last, lastOK := first, ok
		if ranged {
			last, lastOK = loopbackUIDValue(lastText, highest)
		}
		if !ok || !lastOK || first > last || last-first > 64 || len(uids)+int(last-first) > 64 {
			return nil, false
		}
		for uid := first; uid <= last; uid++ {
			uids = append(uids, uid)
		}
	}
	return uids, len(uids) > 0
}

func loopbackUIDValue(token string, highest uint32) (uint32, bool) {
	if token == "*" {
		return highest, highest > 0
	}
	number, err := strconv.ParseUint(token, 10, 32)
	if err != nil || number < 1 {
		return 0, false
	}
	return uint32(number), true
}

// loopbackTokenize parses space-separated atoms and simple quoted strings. The fake
// rejects literals and unmatched quotes instead of guessing.
func loopbackTokenize(input string) ([]string, bool) {
	tokens := make([]string, 0, 4)
	for rest := strings.TrimSpace(input); rest != ""; {
		rest = strings.TrimLeft(rest, " ")
		if rest == "" {
			break
		}
		if rest[0] == '"' {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				return nil, false
			}
			tokens = append(tokens, rest[1:1+end])
			rest = rest[2+end:]
			continue
		}
		end := strings.IndexByte(rest, ' ')
		if end < 0 {
			end = len(rest)
		}
		field := rest[:end]
		if strings.ContainsAny(field, "(){}%*\"\\") {
			return nil, false
		}
		tokens = append(tokens, field)
		rest = rest[end:]
	}
	return tokens, true
}
