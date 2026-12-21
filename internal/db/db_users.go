package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

func (d *DB) GetUser(jid string) *User {
	jid = d.resolveIdentity(jid)
	d.mu.Lock()
	defer d.mu.Unlock()

	var u User
	var achJSON, invJSON string
	err := d.queryRow(`SELECT jid, nome, coins, xp, level, daily, wins, losses, achievements, inventory, spouse, married_at, created_at FROM users WHERE jid = ?`, jid).
		Scan(&u.JID, &u.Nome, &u.Coins, &u.XP, &u.Level, &u.Daily, &u.Wins, &u.Losses, &achJSON, &invJSON, &u.Spouse, &u.MarriedAt, &u.CreatedAt)
	if err == sql.ErrNoRows {
		now := time.Now().UnixMilli()
		u = User{
			JID:          jid,
			Level:        1,
			Achievements: []string{},
			Inventory:    []string{},
			CreatedAt:    now,
		}
		_, _ = d.exec(`INSERT INTO users (jid, level, created_at) VALUES (?, 1, ?) ON CONFLICT(jid) DO NOTHING`, jid, now)
		return &u
	} else if err != nil {
		return &User{JID: jid, Level: 1, Achievements: []string{}, Inventory: []string{}}
	}
	_ = json.Unmarshal([]byte(achJSON), &u.Achievements)
	_ = json.Unmarshal([]byte(invJSON), &u.Inventory)
	if u.Achievements == nil {
		u.Achievements = []string{}
	}
	if u.Inventory == nil {
		u.Inventory = []string{}
	}
	return &u
}

func (d *DB) SaveUser(u *User) error {
	u.JID = normJID(u.JID)
	achJSON, _ := json.Marshal(u.Achievements)
	invJSON, _ := json.Marshal(u.Inventory)
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO users (jid, nome, coins, xp, level, daily, wins, losses, achievements, inventory, spouse, married_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			nome=excluded.nome, coins=excluded.coins, xp=excluded.xp, level=excluded.level,
			daily=excluded.daily, wins=excluded.wins, losses=excluded.losses,
			achievements=excluded.achievements, inventory=excluded.inventory,
			spouse=excluded.spouse, married_at=excluded.married_at`,
		u.JID, u.Nome, u.Coins, u.XP, u.Level, u.Daily, u.Wins, u.Losses,
		string(achJSON), string(invJSON), u.Spouse, u.MarriedAt, u.CreatedAt)
	return err
}

func XPForLevel(level int64, base int64, mult float64) int64 {
	if level <= 1 {
		return base
	}
	if base <= 0 {
		return 0
	}
	// The curve is exponential: at high levels base*mult^(level-1) overflows
	// float64 to +Inf and int64(...) wraps to a negative value. A negative
	// requirement would make the level-up loop in AddExp run forever, so clamp
	// to the largest representable value instead.
	v := float64(base) * math.Pow(mult, float64(level-1))
	if math.IsInf(v, 0) || math.IsNaN(v) || v >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	if r := int64(math.Round(v)); r > 0 {
		return r
	}
	return 1
}

func (d *DB) AddXP(jid string, amount int64, base int64, mult float64) (leveled bool, newLevel int64) {
	u := d.GetUser(jid)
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
	_ = d.SaveUser(u)
	return leveled, u.Level
}

func (d *DB) AddCoins(jid string, amount int64) int64 {
	u := d.GetUser(jid)
	u.Coins += amount
	if u.Coins < 0 {
		u.Coins = 0
	}
	_ = d.SaveUser(u)
	return u.Coins
}

func (d *DB) TopUsers(orderBy string, limit int) []*User {
	if orderBy != "coins" && orderBy != "level" && orderBy != "wins" {
		orderBy = "level"
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(fmt.Sprintf(`SELECT jid, nome, coins, xp, level, wins, losses FROM users ORDER BY %s DESC, xp DESC LIMIT ?`, orderBy), limit)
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

// Donos & Premium
func (d *DB) IsDonoExtra(jid string) bool {
	jid = d.resolveIdentity(jid)
	d.mu.RLock()
	defer d.mu.RUnlock()
	var count int
	_ = d.queryRow(`SELECT COUNT(1) FROM donos WHERE jid = ?`, jid).Scan(&count)
	return count > 0
}

func (d *DB) AddDono(jid string) error {
	jid = d.resolveIdentity(jid)
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO donos (jid) VALUES (?) ON CONFLICT(jid) DO NOTHING`, jid)
	return err
}

func (d *DB) DelDono(jid string) error {
	jid = d.resolveIdentity(jid)
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM donos WHERE jid = ?`, jid)
	return err
}

func (d *DB) ListDonos() []string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT jid FROM donos`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var j string
		if rows.Scan(&j) == nil {
			out = append(out, j)
		}
	}
	return out
}

func (d *DB) IsPremium(jid string) bool {
	jid = d.resolveIdentity(jid)
	d.mu.RLock()
	defer d.mu.RUnlock()
	var exp int64
	err := d.queryRow(`SELECT expires_at FROM premium_users WHERE jid = ?`, jid).Scan(&exp)
	if err != nil {
		return false
	}
	if exp > 0 && exp < time.Now().UnixMilli() {
		return false
	}
	return true
}

func (d *DB) AddPremium(jid string, days int) error {
	jid = d.resolveIdentity(jid)
	var exp int64
	if days > 0 {
		exp = time.Now().Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO premium_users (jid, expires_at) VALUES (?, ?) ON CONFLICT(jid) DO UPDATE SET expires_at=excluded.expires_at`, jid, exp)
	return err
}

func (d *DB) DelPremium(jid string) error {
	jid = d.resolveIdentity(jid)
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM premium_users WHERE jid = ?`, jid)
	return err
}

func (d *DB) ListPremium() []string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT jid, expires_at FROM premium_users`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	now := time.Now().UnixMilli()
	var out []string
	for rows.Next() {
		var j string
		var exp int64
		if rows.Scan(&j, &exp) == nil {
			if exp == 0 || exp > now {
				out = append(out, j)
			}
		}
	}
	return out
}
