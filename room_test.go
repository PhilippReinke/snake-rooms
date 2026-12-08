package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRoomDeletionRequiresCreatorBrowser(t *testing.T) {
	m := &manager{rooms: make(map[string]*room), mainRoom: "main"}
	m.rooms[m.mainRoom] = newRoom(m.mainRoom, "Main Arena", false,
		roomSettings{arenaSize: defaultArenaSize}, nil, nil)
	t.Cleanup(func() {
		for _, room := range m.rooms {
			close(room.done)
		}
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/rooms", m.listRooms)
	mux.HandleFunc("POST /api/rooms/create", m.createRoom)
	mux.HandleFunc("DELETE /api/rooms/{id}", m.deleteRoom)
	request := func(method, path, body string, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://game.example"+path, strings.NewReader(body))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		req.Header.Set("Origin", origin)
		result := httptest.NewRecorder()
		mux.ServeHTTP(result, req)
		return result
	}
	create := func(body string, cookie *http.Cookie) (string, *http.Cookie) {
		t.Helper()
		res := request(http.MethodPost, "/api/rooms/create", body, cookie, "")
		var result struct{ ID string }
		if res.Code != http.StatusCreated || json.Unmarshal(res.Body.Bytes(), &result) != nil || result.ID == "" {
			t.Fatalf("room creation failed: %d %s", res.Code, res.Body)
		}
		if cookie == nil {
			cookies := res.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Name != roomOwnerCookie || !cookies[0].HttpOnly {
				t.Fatal("creation did not establish browser ownership")
			}
			cookie = cookies[0]
		}
		return result.ID, cookie
	}
	publicID, owner := create(`{"name":"Public"}`, nil)
	privateID, _ := create(`{"name":"Private","private":true,"password":"test"}`, owner)

	roomList := func(cookie *http.Cookie) map[string]bool {
		t.Helper()
		res := request(http.MethodGet, "/api/rooms", "", cookie, "")
		var rooms []struct {
			ID        string
			CanDelete bool
		}
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &rooms) != nil {
			t.Fatalf("room list failed: %d %s", res.Code, res.Body)
		}
		listed := make(map[string]bool)
		for _, room := range rooms {
			listed[room.ID] = room.CanDelete
		}
		return listed
	}
	guestRooms := roomList(nil)
	if _, exists := guestRooms[privateID]; exists || guestRooms[publicID] {
		t.Fatal("guest saw private rooms or received delete access")
	}
	ownerRooms := roomList(owner)
	if !ownerRooms[publicID] || !ownerRooms[privateID] || ownerRooms[m.mainRoom] {
		t.Fatal("creator should be able to delete both rooms and the main room must be protected")
	}
	for _, attempt := range []struct {
		id     string
		cookie *http.Cookie
		origin string
		status int
	}{
		{publicID, nil, "", http.StatusNotFound},
		{publicID, owner, "https://elsewhere.example", http.StatusForbidden},
		{m.mainRoom, owner, "", http.StatusNotFound},
	} {
		if res := request(http.MethodDelete, "/api/rooms/"+attempt.id, "", attempt.cookie, attempt.origin); res.Code != attempt.status {
			t.Fatalf("delete returned %d, want %d", res.Code, attempt.status)
		}
	}
	for _, id := range []string{publicID, privateID} {
		room := m.room(id)
		if !room.add(&client{id: "playing"}, "Player") {
			t.Fatal("could not join the room before deletion")
		}
		if res := request(http.MethodDelete, "/api/rooms/"+id, "", owner, ""); res.Code != http.StatusNoContent {
			t.Fatalf("owner deletion failed: %d %s", res.Code, res.Body)
		}
		if m.room(id) != nil || room.add(&client{id: "late"}, "Late") {
			t.Fatal("deleted room is still joinable")
		}
		select {
		case <-room.done:
		default:
			t.Fatal("players were not signaled that the room closed")
		}
	}
	if rooms := roomList(owner); len(rooms) != 1 {
		t.Fatalf("deleted rooms still listed: %v", rooms)
	}
}
