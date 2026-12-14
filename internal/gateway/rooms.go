package gateway

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	maxRooms        = 32
	roomTTL         = 45 * time.Minute
	maxRoomMessages = 80
	maxRoomMembers  = 32
	maxRoomTitle    = 64
	maxRoomAuthor   = 32
	maxRoomText     = 4000
	maxRoomModel    = 64
	roomPostGap     = 400 * time.Millisecond
	roomKeepalive   = 20 * time.Second
)

var roomWords = []string{
	"cedar", "maple", "birch", "spruce", "hemlock", "arbutus", "alder", "willow",
	"orca", "raven", "heron", "salmon", "otter", "eagle", "harbor", "cove",
}

var roomCodeRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{2,31}$`)

func validRoomCode(s string) bool { return roomCodeRE.MatchString(s) }

// roomMessage is one ephemeral message inside a co-creative group room. Kept strictly in memory;
// never written to SQLite or logged.
type roomMessage struct {
	ID     int64     `json:"id"`
	Author string    `json:"author"`
	Kind   string    `json:"kind"` // "human" or "ai"
	Text   string    `json:"text"`
	Box    string    `json:"box,omitempty"`
	Model  string    `json:"model,omitempty"`
	TS     time.Time `json:"ts"`
}

type roomSnapshot struct {
	Code      string        `json:"code"`
	Title     string        `json:"title"`
	Members   []string      `json:"members"`
	Messages  []roomMessage `json:"messages"`
	CreatedAt time.Time     `json:"created_at"`
}

type chatRoom struct {
	code      string
	title     string
	createdAt time.Time
	touchedAt time.Time
	nextID    int64
	members   []string
	messages  []roomMessage
	subs      map[chan roomMessage]struct{}
}

// roomState holds ephemeral co-creative group chat rooms in memory only.
type roomState struct {
	mu     sync.Mutex
	rooms  map[string]*chatRoom
	lastBy map[string]time.Time // client IP -> last post time
}

func randomRoomCode() string {
	w := roomWords[randInt(len(roomWords))]
	n := 1000 + randInt(9000)
	return fmt.Sprintf("%s-%d", w, n)
}

func randInt(maxN int) int {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(maxN)))
	if err != nil {
		return 0
	}
	return int(n.Int64())
}

// cleanRoomMessage strips control and bidi formatting characters while preserving intentional
// newlines and spaces for multi-line messages and code snippets.
func cleanRoomMessage(s string, limit int) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r == '\n' || r == '\t' {
			b.WriteRune(r)
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	runes := []rune(out)
	if len(runes) > limit {
		return strings.TrimSpace(string(runes[:limit]))
	}
	return out
}

func (rs *roomState) pruneLocked(now time.Time) {
	for code, rm := range rs.rooms {
		if now.Sub(rm.touchedAt) > roomTTL {
			for ch := range rm.subs {
				close(ch)
			}
			delete(rs.rooms, code)
		}
	}
	for len(rs.rooms) >= maxRooms {
		var oldestCode string
		var oldestAt time.Time
		for code, rm := range rs.rooms {
			if oldestCode == "" || rm.touchedAt.Before(oldestAt) {
				oldestCode, oldestAt = code, rm.touchedAt
			}
		}
		if oldestCode == "" {
			break
		}
		for ch := range rs.rooms[oldestCode].subs {
			close(ch)
		}
		delete(rs.rooms, oldestCode)
	}
}

func (rm *chatRoom) addMember(name string) {
	if name == "" {
		return
	}
	for _, m := range rm.members {
		if strings.EqualFold(m, name) {
			return
		}
	}
	if len(rm.members) >= maxRoomMembers {
		rm.members = rm.members[1:]
	}
	rm.members = append(rm.members, name)
}

func (rm *chatRoom) snapshot() roomSnapshot {
	members := append([]string{}, rm.members...)
	msgs := append([]roomMessage{}, rm.messages...)
	return roomSnapshot{
		Code:      rm.code,
		Title:     rm.title,
		Members:   members,
		Messages:  msgs,
		CreatedAt: rm.createdAt,
	}
}

// createRoom opens a new ephemeral co-creative group room (POST /api/rooms).
func (g *Gateway) createRoom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title  string `json:"title"`
		Handle string `json:"handle"`
	}
	if r.ContentLength != 0 {
		if !decodeJSON(w, r, maxJSONBody, &req) {
			return
		}
	}
	title := cleanBanterText(req.Title, maxRoomTitle)
	if title == "" {
		title = "Co-Create Room"
	}
	handle := cleanBanterText(req.Handle, maxRoomAuthor)
	now := g.now().UTC()

	g.rooms.mu.Lock()
	if g.rooms.rooms == nil {
		g.rooms.rooms = map[string]*chatRoom{}
	}
	g.rooms.pruneLocked(now)
	var code string
	for range 10 {
		cand := randomRoomCode()
		if _, exists := g.rooms.rooms[cand]; !exists {
			code = cand
			break
		}
	}
	if code == "" {
		g.rooms.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "could not allocate room code")
		return
	}
	rm := &chatRoom{
		code:      code,
		title:     title,
		createdAt: now,
		touchedAt: now,
		members:   []string{},
		messages:  []roomMessage{},
		subs:      map[chan roomMessage]struct{}{},
	}
	rm.addMember(handle)
	g.rooms.rooms[code] = rm
	snap := rm.snapshot()
	g.rooms.mu.Unlock()

	writeJSON(w, http.StatusOK, snap)
}

// getRoom returns the current snapshot of a room (GET /api/rooms/{code}).
func (g *Gateway) getRoom(w http.ResponseWriter, r *http.Request) {
	code := strings.ToLower(strings.TrimSpace(r.PathValue("code")))
	if !validRoomCode(code) {
		writeError(w, http.StatusBadRequest, "invalid room code")
		return
	}
	now := g.now().UTC()
	g.rooms.mu.Lock()
	rm, ok := g.rooms.rooms[code]
	if ok && now.Sub(rm.touchedAt) > roomTTL {
		for ch := range rm.subs {
			close(ch)
		}
		delete(g.rooms.rooms, code)
		ok = false
	}
	if !ok {
		g.rooms.mu.Unlock()
		writeError(w, http.StatusNotFound, "room not found or expired")
		return
	}
	snap := rm.snapshot()
	g.rooms.mu.Unlock()

	writeJSON(w, http.StatusOK, snap)
}

// postRoomMessage appends a human or AI message to a room and broadcasts it to all live listeners
// (POST /api/rooms/{code}/messages).
func (g *Gateway) postRoomMessage(w http.ResponseWriter, r *http.Request) {
	code := strings.ToLower(strings.TrimSpace(r.PathValue("code")))
	if !validRoomCode(code) {
		writeError(w, http.StatusBadRequest, "invalid room code")
		return
	}
	var req struct {
		Author string `json:"author"`
		Text   string `json:"text"`
		Kind   string `json:"kind"`
		Box    string `json:"box"`
		Model  string `json:"model"`
	}
	if !decodeJSON(w, r, maxJSONBody, &req) {
		return
	}
	author := cleanBanterText(req.Author, maxRoomAuthor)
	if author == "" {
		writeError(w, http.StatusBadRequest, "author is required")
		return
	}
	text := cleanRoomMessage(req.Text, maxRoomText)
	if text == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind == "" {
		kind = "human"
	}
	if kind != "human" && kind != "ai" {
		writeError(w, http.StatusBadRequest, `kind must be "human" or "ai"`)
		return
	}
	box := strings.ToLower(strings.TrimSpace(req.Box))
	if box != "" && !validBoxName(box) {
		writeError(w, http.StatusBadRequest, "invalid box name")
		return
	}
	model := cleanBanterText(req.Model, maxRoomModel)
	now := g.now().UTC()
	ip := clientIP(r)

	g.rooms.mu.Lock()
	if g.rooms.lastBy == nil {
		g.rooms.lastBy = map[string]time.Time{}
	}
	if prev, seen := g.rooms.lastBy[ip]; seen && now.Sub(prev) < roomPostGap {
		g.rooms.mu.Unlock()
		writeError(w, http.StatusTooManyRequests, "slow down between room messages")
		return
	}
	rm, ok := g.rooms.rooms[code]
	if !ok || now.Sub(rm.touchedAt) > roomTTL {
		g.rooms.mu.Unlock()
		writeError(w, http.StatusNotFound, "room not found or expired")
		return
	}
	g.rooms.lastBy[ip] = now
	rm.touchedAt = now
	rm.nextID++
	msg := roomMessage{
		ID:     rm.nextID,
		Author: author,
		Kind:   kind,
		Text:   text,
		Box:    box,
		Model:  model,
		TS:     now,
	}
	if kind == "human" {
		rm.addMember(author)
	}
	rm.messages = append(rm.messages, msg)
	if len(rm.messages) > maxRoomMessages {
		rm.messages = rm.messages[len(rm.messages)-maxRoomMessages:]
	}
	for ch := range rm.subs {
		select {
		case ch <- msg:
		default:
			// Slow subscriber drops rather than blocking the room.
		}
	}
	g.rooms.mu.Unlock()

	writeJSON(w, http.StatusOK, msg)
}

// streamRoom streams room updates over Server-Sent Events (GET /api/rooms/{code}/stream).
func (g *Gateway) streamRoom(w http.ResponseWriter, r *http.Request) {
	code := strings.ToLower(strings.TrimSpace(r.PathValue("code")))
	if !validRoomCode(code) {
		writeError(w, http.StatusBadRequest, "invalid room code")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	now := g.now().UTC()
	ch := make(chan roomMessage, 16)

	g.rooms.mu.Lock()
	rm, exists := g.rooms.rooms[code]
	if !exists || now.Sub(rm.touchedAt) > roomTTL {
		g.rooms.mu.Unlock()
		writeError(w, http.StatusNotFound, "room not found or expired")
		return
	}
	rm.subs[ch] = struct{}{}
	snap := rm.snapshot()
	g.rooms.mu.Unlock()

	defer func() {
		g.rooms.mu.Lock()
		if cur, ok := g.rooms.rooms[code]; ok {
			delete(cur.subs, ch)
		}
		g.rooms.mu.Unlock()
	}()

	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-cache")
	hd.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	if b, err := json.Marshal(snap); err == nil {
		_, _ = fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", b)
		flusher.Flush()
	}

	ticker := time.NewTicker(roomKeepalive)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case msg, open := <-ch:
			if !open {
				return
			}
			if b, err := json.Marshal(msg); err == nil {
				_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
				flusher.Flush()
			}
		}
	}
}
