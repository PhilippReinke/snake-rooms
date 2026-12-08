package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed web/*
var webFiles embed.FS

type client struct {
	id     string
	ws     *wsConn
	out    chan []byte
	frames chan roomFrame
	done   chan struct{}
}

// The room is the only producer. Replace any unsent movement update.
func (c *client) queueFrame(frame roomFrame) {
	select {
	case <-c.frames:
	default:
	}
	select {
	case c.frames <- frame:
	default:
	}
}

func (c *client) send(data []byte) {
	select {
	case c.out <- data:
	default:
		// Movement updates use a separate, replaceable slot.
	}
}

func (c *client) sendJSON(v any) {
	data, err := json.Marshal(v)
	if err == nil {
		c.send(data)
	}
}

func (c *client) writeLoop(roomDone <-chan struct{}) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	defer c.ws.close()
	var lastFood []*foodUpdate
	for {
		select {
		case frame := <-c.frames:
			if lastFood == nil {
				lastFood = make([]*foodUpdate, len(frame.food))
			}
			if err := c.ws.writeRoomFrame(frame, lastFood); err != nil {
				return
			}
		case data := <-c.out:
			if err := c.ws.writeFrame(1, data); err != nil {
				return
			}
		case <-ticker.C:
			if err := c.ws.writeFrame(9, nil); err != nil {
				return
			}
		case <-c.done:
			return
		case <-roomDone:
			// Close code 1001 followed by the reason shown in the lounge.
			c.ws.writeFrame(8, []byte("\x03\xe9Room was deleted."))
			return
		}
	}
}

type manager struct {
	mu       sync.RWMutex
	rooms    map[string]*room
	attempts map[string]*attempt
	mainRoom string
}

type attempt struct {
	count int
	until time.Time
}

func newManager() *manager {
	m := &manager{rooms: make(map[string]*room),
		attempts: make(map[string]*attempt)}
	m.mainRoom = newID()
	m.rooms[m.mainRoom] = newRoom(m.mainRoom, "Main Arena",
		false, roomSettings{arenaSize: defaultArenaSize}, nil, nil)
	go m.cleanLoop()
	return m
}

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func passwordHash(password string, salt []byte) []byte {
	return derivePassword([]byte(password), salt, 200_000)
}

func validName(s string, max int) bool {
	if s == "" || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func (m *manager) room(id string) *room {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rooms[id]
}

// The manager and room locks are held whenever a room is removed.
func (m *manager) removeRoom(r *room) {
	r.closed.Store(true)
	close(r.done)
	delete(m.rooms, r.id)
}

func (m *manager) cleanLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for now := range ticker.C {
		m.mu.Lock()
		for id, r := range m.rooms {
			if id == m.mainRoom || r.count.Load() != 0 ||
				now.Unix()-r.lastUsed.Load() < 300 {
				continue
			}
			r.mu.Lock()
			if len(r.players) == 0 {
				m.removeRoom(r)
			}
			r.mu.Unlock()
		}
		for ip, a := range m.attempts {
			if now.After(a.until) {
				delete(m.attempts, ip)
			}
		}
		m.mu.Unlock()
	}
}

func (m *manager) canTry(ip string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.attempts[ip]
	return a == nil || time.Now().After(a.until) || a.count < 6
}

func (m *manager) failedTry(ip string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.attempts[ip]
	if a == nil || time.Now().After(a.until) {
		a = &attempt{until: time.Now().Add(time.Minute)}
		m.attempts[ip] = a
	}
	a.count++
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func sameOrigin(r *http.Request) bool {
	value := r.Header.Get("Origin")
	if value == "" {
		return true
	}
	origin, err := url.Parse(value)
	return err == nil && origin.Host == r.Host &&
		(origin.Scheme == "http" || origin.Scheme == "https")
}

func clientIP(r *http.Request) string {
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip != "127.0.0.1" && ip != "::1" {
		return ip
	}
	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	last := strings.TrimSpace(forwarded[len(forwarded)-1])
	if net.ParseIP(last) != nil {
		return last
	}
	return ip
}

const roomOwnerCookie = "snake-room-owner"

func roomOwner(r *http.Request) string {
	cookie, err := r.Cookie(roomOwnerCookie)
	if err != nil || len(cookie.Value) != 32 {
		return ""
	}
	return cookie.Value
}

func (r *room) ownedBy(owner string) bool {
	return owner != "" && subtle.ConstantTimeCompare([]byte(r.owner), []byte(owner)) == 1
}

func (m *manager) listRooms(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, 405, "method not allowed")
		return
	}
	type info struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Players   int32  `json:"players"`
		Bots      bool   `json:"bots"`
		BotCount  int    `json:"botCount"`
		ArenaSize int    `json:"arenaSize"`
		Private   bool   `json:"private"`
		CanDelete bool   `json:"canDelete"`
	}
	rooms := make([]info, 0)
	owner := roomOwner(r)
	m.mu.RLock()
	for _, room := range m.rooms {
		owned := room.ownedBy(owner)
		if !room.private || owned {
			rooms = append(rooms, info{
				ID: room.id, Name: room.name, Players: room.count.Load(),
				Bots: room.settings.botCount > 0, BotCount: room.settings.botCount,
				ArenaSize: room.settings.arenaSize, Private: room.private, CanDelete: owned,
			})
		}
	}
	m.mu.RUnlock()
	writeJSON(w, 200, rooms)
}

func (m *manager) createRoom(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, 405, "method not allowed")
		return
	}
	if !sameOrigin(r) {
		writeError(w, 403, "invalid origin")
		return
	}
	var req struct {
		Name      string `json:"name"`
		Private   bool   `json:"private"`
		Bots      bool   `json:"bots"`
		BotCount  *int   `json:"botCount"`
		ArenaSize *int   `json:"arenaSize"`
		Password  string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if json.NewDecoder(r.Body).Decode(&req) != nil {
		writeError(w, 400, "invalid room settings")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validName(req.Name, 32) ||
		(req.Private && (len(req.Password) < 4 ||
			len(req.Password) > 72)) {
		writeError(w, 400, "enter a room name and a password of "+
			"4 to 72 characters")
		return
	}
	settings := roomSettings{arenaSize: defaultArenaSize}
	if req.ArenaSize != nil {
		settings.arenaSize = *req.ArenaSize
	}
	if req.BotCount != nil {
		settings.botCount = *req.BotCount
	} else if req.Bots {
		settings.botCount = legacyBotCount
		settings.fillBots = true
	}
	if settings.arenaSize < minArenaSize || settings.arenaSize > maxArenaSize {
		writeError(w, 400, "arena diameter must be 1500 to 6000")
		return
	}
	if settings.botCount < 0 || settings.botCount > len(botIDs) {
		writeError(w, 400, "bot count must be 0 to 12")
		return
	}
	var salt, hash []byte
	if req.Private {
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			writeError(w, 500, "could not create room")
			return
		}
		hash = passwordHash(req.Password, salt)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.rooms) >= 64 {
		writeError(w, 503, "too many rooms; try again later")
		return
	}
	id := newID()
	owner := roomOwner(r)
	if owner == "" {
		owner = newID() + newID()
		http.SetCookie(w, &http.Cookie{Name: roomOwnerCookie, Value: owner,
			Path: "/api/rooms", HttpOnly: true, SameSite: http.SameSiteStrictMode,
			Secure: r.TLS != nil || strings.HasPrefix(r.Header.Get("Origin"), "https://")})
	}
	room := newRoom(id, req.Name, req.Private, settings, salt, hash)
	room.owner = owner
	m.rooms[id] = room
	writeJSON(w, 201, map[string]string{"id": id})
}

func (m *manager) deleteRoom(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeError(w, 403, "invalid origin")
		return
	}
	owner := roomOwner(r)
	m.mu.Lock()
	room := m.rooms[r.PathValue("id")]
	if room == nil || !room.ownedBy(owner) {
		m.mu.Unlock()
		writeError(w, 404, "room is missing or belongs to another browser")
		return
	}
	room.mu.Lock()
	m.removeRoom(room)
	room.mu.Unlock()
	m.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (m *manager) handleWS(w http.ResponseWriter, r *http.Request) {
	ws, err := upgradeWS(w, r)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	defer ws.close()
	data, err := ws.readText()
	if err != nil {
		return
	}
	var join struct {
		Type     string `json:"type"`
		Room     string `json:"room"`
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if json.Unmarshal(data, &join) != nil || join.Type != "join" {
		ws.writeFrame(1, []byte(`{"type":"error","message":`+
			`"Invalid join request"}`))
		return
	}
	join.Name = strings.TrimSpace(join.Name)
	room := m.room(join.Room)
	if !validName(join.Name, 20) || room == nil ||
		room.closed.Load() {
		ws.writeFrame(1, []byte(`{"type":"error",`+
			`"message":"Room or name is invalid"}`))
		return
	}
	ip := clientIP(r)
	if room.private {
		if !m.canTry(ip) {
			ws.writeFrame(1, []byte(`{"type":"error",`+
				`"message":"Too many attempts; try later"}`))
			return
		}
		if subtle.ConstantTimeCompare(passwordHash(join.Password,
			room.salt), room.password) != 1 {
			m.failedTry(ip)
			ws.writeFrame(1, []byte(`{"type":"error",`+
				`"message":"Incorrect password"}`))
			return
		}
	}
	c := &client{id: newID(), ws: ws, out: make(chan []byte, 4),
		frames: make(chan roomFrame, 1), done: make(chan struct{})}
	if !room.add(c, join.Name) {
		ws.writeFrame(1, []byte(`{"type":"error",`+
			`"message":"Room is full or closed"}`))
		return
	}
	defer room.remove(c.id)
	welcome, _ := json.Marshal(struct {
		Type          string `json:"type"`
		ID            string `json:"id"`
		Room          string `json:"room"`
		ArenaSize     int    `json:"arenaSize"`
		TickRate      int    `json:"tickRate"`
		SnapshotTicks int    `json:"snapshotTicks"`
		FoodCellSize  int    `json:"foodCellSize"`
		PathScale     int    `json:"pathScale"`
		BodySpacing   int    `json:"bodySpacing"`
	}{Type: "welcome", ID: c.id, Room: room.id, ArenaSize: room.settings.arenaSize,
		TickRate: tickRate, SnapshotTicks: snapshotEvery, FoodCellSize: foodCellSize,
		PathScale: pathScale, BodySpacing: bodySpacing})
	if err := ws.writeFrame(1, welcome); err != nil {
		return
	}
	go c.writeLoop(room.done)
	defer close(c.done)
	for {
		data, err := ws.readText()
		if err != nil {
			return
		}
		var input struct {
			Type  string   `json:"type"`
			Angle *float64 `json:"angle"`
			Turn  int      `json:"turn"`
			Boost bool     `json:"boost"`
		}
		if json.Unmarshal(data, &input) != nil ||
			input.Type != "input" {
			continue
		}
		room.input(c.id, input.Angle, input.Turn, input.Boost)
	}
}

func main() {
	m := newManager()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/rooms", m.listRooms)
	mux.HandleFunc("POST /api/rooms/create", m.createRoom)
	mux.HandleFunc("DELETE /api/rooms/{id}", m.deleteRoom)
	mux.HandleFunc("/ws", m.handleWS)
	static, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(static)))
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	srv := &http.Server{Addr: addr, Handler: mux,
		ReadHeaderTimeout: 5 * time.Second}
	log.Printf("listening on %s", addr)
	if err := srv.ListenAndServe(); !errors.Is(err,
		http.ErrServerClosed) {
		log.Fatal(err)
	}
}
