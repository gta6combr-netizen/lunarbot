package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// normScope keeps a stable, non-empty scope key. The handler always passes a
// real chatID, but an empty value must never land in a NULL-ish key.
func normScope(scope string) string {
	scope = strings.TrimSpace(scope)
	if scope == "" {
		return "pv"
	}
	return scope
}

// GetScopedUser returns the economy values for one scope (group or PV) merged
// with the user's global identity (name, achievements, inventory, spouse).
func (d *DB) GetScopedUser(scope, jid string) *User {
	jid = d.resolveIdentity(jid)
	scope = normScope(scope)
	global := d.GetUser(jid) // ensures the users row exists; carries global fields

	d.mu.Lock()
	defer d.mu.Unlock()
	var coins, xp, level, daily, wins, losses int64
	err := d.queryRow(`SELECT coins, xp, level, daily, wins, losses FROM economy WHERE scope_id = ? AND jid = ?`, scope, jid).
		Scan(&coins, &xp, &level, &daily, &wins, &losses)
	if err == sql.ErrNoRows {
		_, _ = d.exec(`INSERT INTO economy (scope_id, jid, level) VALUES (?, ?, 1) ON CONFLICT(scope_id, jid) DO NOTHING`, scope, jid)
		level = 1
	} else if err != nil {
		level = 1
	}
	u := *global
	u.Coins, u.XP, u.Level, u.Daily, u.Wins, u.Losses = coins, xp, level, daily, wins, losses
	return &u
}

// saveGlobalIdentity writes only the cross-group fields to the users table,
// leaving the legacy economy columns untouched (kept for rollback).
func (d *DB) saveGlobalIdentity(u *User) error {
	u.JID = d.resolveIdentity(u.JID)
	if u.CreatedAt == 0 {
		u.CreatedAt = time.Now().UnixMilli()
	}
	achJSON, _ := json.Marshal(u.Achievements)
	invJSON, _ := json.Marshal(u.Inventory)
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO users (jid, nome, achievements, inventory, spouse, married_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			nome=excluded.nome, achievements=excluded.achievements,
			inventory=excluded.inventory, spouse=excluded.spouse,
			married_at=excluded.married_at`,
		u.JID, u.Nome, string(achJSON), string(invJSON), u.Spouse, u.MarriedAt, u.CreatedAt)
	return err
}

// SaveScopedUser persists economy values for the scope plus the global identity.
func (d *DB) SaveScopedUser(scope string, u *User) error {
	u.JID = d.resolveIdentity(u.JID)
	if err := d.saveGlobalIdentity(u); err != nil {
		return err
	}
	scope = normScope(scope)
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO economy (scope_id, jid, coins, xp, level, daily, wins, losses)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(scope_id, jid) DO UPDATE SET
			coins=excluded.coins, xp=excluded.xp, level=excluded.level,
			daily=excluded.daily, wins=excluded.wins, losses=excluded.losses`,
		scope, u.JID, u.Coins, u.XP, u.Level, u.Daily, u.Wins, u.Losses)
	return err
}

// AddScopedCoins credits/debits coins within one scope and returns the balance.
func (d *DB) AddScopedCoins(scope, jid string, amount int64) int64 {
	u := d.GetScopedUser(scope, jid)
	u.Coins += amount
	if u.Coins < 0 {
		u.Coins = 0
	}
	_ = d.SaveScopedUser(scope, u)
	return u.Coins
}

// SpendScopedCoins deducts only if the scope balance covers it, atomically.
func (d *DB) SpendScopedCoins(scope, jid string, amount int64) (int64, bool) {
	jid = d.resolveIdentity(jid)
	scope = normScope(scope)
	if amount <= 0 {
		return d.GetScopedUser(scope, jid).Coins, true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.exec(`UPDATE economy SET coins = coins - ? WHERE scope_id = ? AND jid = ? AND coins >= ?`, amount, scope, jid, amount)
	if err != nil {
		return 0, false
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return 0, false
	}
	var bal int64
	_ = d.queryRow(`SELECT coins FROM economy WHERE scope_id = ? AND jid = ?`, scope, jid).Scan(&bal)
	return bal, true
}

// AddScopedXP adds XP within one scope, applying level-ups, and returns them.
func (d *DB) AddScopedXP(scope, jid string, amount int64, base int64, mult float64) (leveled bool, newLevel int64) {
	u := d.GetScopedUser(scope, jid)
	u.XP += amount
	// Bounded loop: a bad config (base<=0, mult<=1) or an overflowed
	// requirement must never spin a worker forever.
	for i := 0; i < 1000; i++ {
		need := XPForLevel(u.Level, base, mult)
		if need <= 0 || u.XP < need {
			break
		}
		u.XP -= need
		u.Level++
		leveled = true
	}
	_ = d.SaveScopedUser(scope, u)
	return leveled, u.Level
}

// SetScopedLevel forces a level within one scope and zeroes the XP, so the
// next level-up counts from scratch. Backs the owner-only .darnivel command.
func (d *DB) SetScopedLevel(scope, jid string, level int64) {
	if level < 1 {
		level = 1
	}
	u := d.GetScopedUser(scope, jid)
	u.Level = level
	u.XP = 0
	_ = d.SaveScopedUser(scope, u)
}

// TopScopedUsers lists the ranking for one scope only.
func (d *DB) TopScopedUsers(scope, orderBy string, limit int) []*User {
	if orderBy != "coins" && orderBy != "level" && orderBy != "wins" {
		orderBy = "level"
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	scope = normScope(scope)
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(fmt.Sprintf(`SELECT e.jid, COALESCE(u.nome, ''), e.coins, e.xp, e.level, e.wins, e.losses
		FROM economy e LEFT JOIN users u ON u.jid = e.jid
		WHERE e.scope_id = ? ORDER BY e.%s DESC, e.xp DESC LIMIT ?`, orderBy), scope, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		u := &User{}
		if err := rows.Scan(&u.JID, &u.Nome, &u.Coins, &u.XP, &u.Level, &u.Wins, &u.Losses); err == nil {
			out = append(out, u)
		}
	}
	return out
}
