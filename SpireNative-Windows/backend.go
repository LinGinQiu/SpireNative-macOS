package main

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"strings"
	"time"
)

type backendStatus int

const (
	free backendStatus = iota
	compatible
	occupied
)

func (s backendStatus) String() string {
	return [...]string{"free", "compatible", "occupied"}[s]
}

type helloModel struct {
	Character string
	Tokenizer struct {
		Flags int `json:"reset_flags"`
	}
}

type helloReply struct {
	OK        bool
	Version   string       `json:"server_version"`
	File      string       `json:"model_file"`
	Character string       `json:"model_character"`
	Flags     int          `json:"reset_flags"`
	UXGuard   bool         `json:"ux_guard_enabled"`
	Models    []helloModel `json:"available_models"`
}

func compatibleHello(reply helloReply) bool {
	if !reply.OK || !reply.UXGuard || reply.Version != advisorVersion ||
		len(reply.Models) != len(roleFlags) || roleFlags[reply.Character] == 0 ||
		roleFlags[reply.Character] != reply.Flags || !strings.HasPrefix(reply.File, "SpireNative ") {
		return false
	}
	seen := make(map[string]bool, len(reply.Models))
	for _, model := range reply.Models {
		flags, known := roleFlags[model.Character]
		if !known || seen[model.Character] || model.Tokenizer.Flags != flags {
			return false
		}
		seen[model.Character] = true
	}
	return true
}

func probeBackend(address string) backendStatus {
	conn, err := net.DialTimeout("tcp4", address, 800*time.Millisecond)
	if err != nil {
		// A failed dial may also indicate a firewall or an occupied port.
		listener, err := net.Listen("tcp4", address)
		if err != nil {
			return occupied
		}
		_ = listener.Close()
		return free
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(800 * time.Millisecond))
	const header = `{"op":"hello","client":"SpireAdvisor/` + advisorVersion + `"}`
	payload := binary.LittleEndian.AppendUint32(nil, uint32(len(header)+4))
	payload = binary.LittleEndian.AppendUint32(payload, uint32(len(header)))
	payload = append(payload, header...)
	if _, err := conn.Write(payload); err != nil {
		return occupied
	}
	var length [4]byte
	if _, err := io.ReadFull(conn, length[:]); err != nil {
		return occupied
	}
	size := binary.LittleEndian.Uint32(length[:])
	if size == 0 || size > 65536 {
		return occupied
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(conn, body); err != nil {
		return occupied
	}
	var reply helloReply
	if json.Unmarshal(body, &reply) != nil || !compatibleHello(reply) {
		return occupied
	}
	return compatible
}
