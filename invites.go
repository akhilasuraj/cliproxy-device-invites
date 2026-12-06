package main

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInviteUnknown  = errors.New("invite not found")
	ErrInviteExpired  = errors.New("invite expired")
	ErrInviteUsed     = errors.New("invite already used")
	ErrInvalidName    = errors.New("device name must be 1-60 characters")
	ErrInvalidCommand = errors.New("command must match ^[a-z][a-z0-9-]{0,31}$")
	ErrDeviceUnknown  = errors.New("device not found")
	ErrDeviceRevoked  = errors.New("device revoked")
)

const (
	inviteLifetime = 30 * time.Minute
	invitePruneAge = 24 * time.Hour
	defaultCommand = "bolt"
)

var commandRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func normalizePlatform(p string) string {
	switch p {
	case "linux", "darwin", "windows":
		return p
	}
	return "unknown"
}

func findDevice(st *State, id string) *Device {
	for i := range st.Devices {
		if st.Devices[i].ID == id {
			return &st.Devices[i]
		}
	}
	return nil
}

// CreateInvite makes a single-use invite valid for 30 minutes and returns the
// plaintext token (never stored). A non-empty deviceID makes it a re-invite:
// name and command come from the existing device and the arguments are ignored.
func (s *Store) CreateInvite(name, command, deviceID string, now time.Time) (string, Invite, error) {
	if deviceID == "" {
		name = strings.TrimSpace(name)
		if n := utf8.RuneCountInString(name); n < 1 || n > 60 {
			return "", Invite{}, ErrInvalidName
		}
		if command == "" {
			command = defaultCommand
		}
		if !commandRe.MatchString(command) {
			return "", Invite{}, ErrInvalidCommand
		}
	}
	token, err := newInviteToken()
	if err != nil {
		return "", Invite{}, err
	}
	id, err := newInviteID()
	if err != nil {
		return "", Invite{}, err
	}
	var inv Invite
	err = s.Update(func(st *State) error {
		if deviceID != "" {
			d := findDevice(st, deviceID)
			if d == nil {
				return ErrDeviceUnknown
			}
			if d.RevokedAt != nil {
				return ErrDeviceRevoked
			}
			name, command = d.Name, d.Command
		}
		kept := make([]Invite, 0, len(st.Invites)+1)
		for _, v := range st.Invites {
			if now.Sub(v.ExpiresAt) > invitePruneAge {
				continue
			}
			kept = append(kept, v)
		}
		inv = Invite{
			ID:        id,
			TokenHash: hashSecret(token),
			Name:      name,
			Command:   command,
			DeviceID:  deviceID,
			CreatedAt: now,
			ExpiresAt: now.Add(inviteLifetime),
		}
		st.Invites = append(kept, inv)
		return nil
	})
	if err != nil {
		return "", Invite{}, err
	}
	return token, inv, nil
}

// checkInvite finds the invite for token and applies the precedence
// cancelled > used > expired.
func checkInvite(st *State, token string, now time.Time) (*Invite, error) {
	h := hashSecret(token)
	for i := range st.Invites {
		v := &st.Invites[i]
		if v.TokenHash != h {
			continue
		}
		switch {
		case v.CanceledAt != nil:
			return nil, ErrInviteUnknown
		case v.UsedAt != nil:
			return nil, ErrInviteUsed
		case !now.Before(v.ExpiresAt):
			return nil, ErrInviteExpired
		}
		return v, nil
	}
	return nil, ErrInviteUnknown
}

// PeekInvite validates a token without consuming it.
func (s *Store) PeekInvite(token string, now time.Time) (Invite, error) {
	var out Invite
	var err error
	s.Read(func(st *State) {
		var v *Invite
		if v, err = checkInvite(st, token, now); err == nil {
			out = *v
		}
	})
	return out, err
}

// Redeem consumes the invite and returns the device and its plaintext key.
// The check and the consume happen in one Update, so exactly one caller wins.
func (s *Store) Redeem(token, platform string, now time.Time) (Device, string, error) {
	// Fast pre-check under Read: bad tokens return before any randomness or
	// state copy. The authoritative check is repeated inside Update.
	var pre error
	s.Read(func(st *State) { _, pre = checkInvite(st, token, now) })
	if pre != nil {
		return Device{}, "", pre
	}
	key, err := newDeviceKey()
	if err != nil {
		return Device{}, "", err
	}
	devID, err := newDeviceID()
	if err != nil {
		return Device{}, "", err
	}
	platform = normalizePlatform(platform)
	var dev Device
	err = s.Update(func(st *State) error {
		v, err := checkInvite(st, token, now)
		if err != nil {
			return err
		}
		if v.DeviceID != "" {
			d := findDevice(st, v.DeviceID)
			if d == nil {
				return ErrDeviceUnknown
			}
			if d.RevokedAt != nil {
				return ErrDeviceRevoked
			}
			d.KeyHash = hashSecret(key)
			d.Platform = platform
			dev = *d
		} else {
			st.Devices = append(st.Devices, Device{
				ID: devID, Name: v.Name, Command: v.Command, Platform: platform,
				KeyHash: hashSecret(key), CreatedAt: now,
			})
			dev = st.Devices[len(st.Devices)-1]
		}
		t := now
		v.UsedAt = &t
		return nil
	})
	if err != nil {
		return Device{}, "", err
	}
	return dev, key, nil
}

// CancelInvite cancels a pending invite; cancelling twice is a no-op.
func (s *Store) CancelInvite(id string, now time.Time) error {
	return s.Update(func(st *State) error {
		for i := range st.Invites {
			v := &st.Invites[i]
			if v.ID != id {
				continue
			}
			if v.UsedAt != nil {
				return ErrInviteUsed
			}
			if v.CanceledAt == nil {
				t := now
				v.CanceledAt = &t
			}
			return nil
		}
		return ErrInviteUnknown
	})
}

// Revoke revokes a device and cancels its pending re-invites. Idempotent.
func (s *Store) Revoke(deviceID string, now time.Time) error {
	return s.Update(func(st *State) error {
		d := findDevice(st, deviceID)
		if d == nil {
			return ErrDeviceUnknown
		}
		if d.RevokedAt != nil {
			return nil
		}
		t := now
		d.RevokedAt = &t
		for i := range st.Invites {
			v := &st.Invites[i]
			if v.DeviceID == deviceID && v.UsedAt == nil && v.CanceledAt == nil {
				c := now
				v.CanceledAt = &c
			}
		}
		return nil
	})
}
