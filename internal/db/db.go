package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type User struct {
	JID          string   `json:"jid"`
	Nome         string   `json:"nome"`
	Coins        int64    `json:"coins"`
	XP           int64    `json:"xp"`
	Level        int64    `json:"level"`
	Daily        int64    `json:"daily"`
	Wins         int64    `json:"wins"`
	Losses       int64    `json:"losses"`
	Achievements []string `json:"achievements"`
	Inventory    []string `json:"inventory"`
	Spouse       string   `json:"spouse"`
	MarriedAt    int64    `json:"married_at"`
	CreatedAt    int64    `json:"created_at"`
}

type WarnEntry struct {
	Count   int      `json:"count"`
	Reasons []string `json:"reasons"`
}

type AFKEntry struct {
	Reason  string `json:"reason"`
	SinceTS int64  `json:"since_ts"`
}

type ScheduledClose struct {
	GroupID       string
	HorarioFechar string
	MinutosAbrir  int
}

type LunarMessage struct {
	Role    string
	Content string
}

type DB struct {
	sql              *sql.DB
	mu               sync.RWMutex
	isPostgres       bool
	historyTrimCount int // trim the oversized history table only every N inserts
}

func Open(dbDir string) (*DB, error) {
	var conn *sql.DB
	var err error
	var isPG bool

	if dbURL := os.Getenv("DATABASE_URL"); dbURL != "" {
		conn, err = sql.Open("pgx", dbURL)
		if err != nil {
			return nil, err
		}
		conn.SetMaxOpenConns(10)
		isPG = true
	} else {
		dbPath := filepath.Join(dbDir, "nyxbot.db")
		dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(1)", dbPath)
		conn, err = sql.Open("sqlite", dsn)
		if err != nil {
			return nil, err
		}
		conn.SetMaxOpenConns(4)
		conn.SetMaxIdleConns(4)
	}

	d := &DB{sql: conn, isPostgres: isPG}
	if err := d.migrate(); err != nil {
		conn.Close()
		return nil, err
	}
	return d, nil
}

func (d *DB) rebind(q string) string {
	if !d.isPostgres || !strings.Contains(q, "?") {
		return q
	}
	var b strings.Builder
	b.Grow(len(q) + 16)
	n := 1
	for i := 0; i < len(q); i++ {
		if q[i] == '?' {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			n++
		} else {
			b.WriteByte(q[i])
		}
	}
	return b.String()
}

func (d *DB) exec(q string, args ...any) (sql.Result, error) {
	return d.sql.Exec(d.rebind(q), args...)
}

func (d *DB) query(q string, args ...any) (*sql.Rows, error) {
	return d.sql.Query(d.rebind(q), args...)
}

func (d *DB) queryRow(q string, args ...any) *sql.Row {
	return d.sql.QueryRow(d.rebind(q), args...)
}

func (d *DB) Close() error {
	return d.sql.Close()
}

func (d *DB) migrate() error {
	idCol := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if d.isPostgres {
		idCol = "BIGSERIAL PRIMARY KEY"
	}

	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			jid TEXT PRIMARY KEY,
			nome TEXT DEFAULT '',
			coins BIGINT DEFAULT 0,
			xp BIGINT DEFAULT 0,
			level BIGINT DEFAULT 1,
			daily BIGINT DEFAULT 0,
			wins BIGINT DEFAULT 0,
			losses BIGINT DEFAULT 0,
			achievements TEXT DEFAULT '[]',
			inventory TEXT DEFAULT '[]',
			spouse TEXT DEFAULT '',
			married_at BIGINT DEFAULT 0,
			created_at BIGINT DEFAULT 0
		);`,
		// Economia isolada por escopo: cada grupo (e cada PV) tem seu próprio
		// saldo, XP, nível, vitórias e derrotas. O escopo é o chatID do chat.
		`CREATE TABLE IF NOT EXISTS economy (
			scope_id TEXT NOT NULL,
			jid TEXT NOT NULL,
			coins BIGINT DEFAULT 0,
			xp BIGINT DEFAULT 0,
			level BIGINT DEFAULT 1,
			daily BIGINT DEFAULT 0,
			wins BIGINT DEFAULT 0,
			losses BIGINT DEFAULT 0,
			PRIMARY KEY (scope_id, jid)
		);`,
		`CREATE TABLE IF NOT EXISTS donos (
			jid TEXT PRIMARY KEY
		);`,
		// Pares LID->PN aprendidos. O mesmo remetente chega ora como LID, ora
		// como telefone; sem isto cada endereço vira uma linha separada.
		`CREATE TABLE IF NOT EXISTS identity_map (
			lid TEXT PRIMARY KEY,
			pn TEXT NOT NULL,
			updated_at BIGINT DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS premium_users (
			jid TEXT PRIMARY KEY,
			expires_at BIGINT DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS group_features (
			group_id TEXT NOT NULL,
			feature TEXT NOT NULL,
			enabled INTEGER DEFAULT 0,
			PRIMARY KEY (group_id, feature)
		);`,
		`CREATE TABLE IF NOT EXISTS group_prefixes (
			group_id TEXT PRIMARY KEY,
			prefix TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS active_groups (
			group_id TEXT PRIMARY KEY,
			expires_at BIGINT DEFAULT 0,
			activated_by TEXT DEFAULT ''
		);`,
		`CREATE TABLE IF NOT EXISTS bot_settings (
			k TEXT PRIMARY KEY,
			v TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS boas_vindas (
			group_id TEXT PRIMARY KEY,
			ativo INTEGER DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS mutes (
			group_id TEXT NOT NULL,
			user_jid TEXT NOT NULL,
			until_ts BIGINT DEFAULT 0,
			PRIMARY KEY (group_id, user_jid)
		);`,
		`CREATE TABLE IF NOT EXISTS warns (
			group_id TEXT NOT NULL,
			user_jid TEXT NOT NULL,
			count INTEGER DEFAULT 0,
			reasons TEXT DEFAULT '[]',
			PRIMARY KEY (group_id, user_jid)
		);`,
		`CREATE TABLE IF NOT EXISTS afk (
			user_jid TEXT PRIMARY KEY,
			reason TEXT DEFAULT '',
			since_ts BIGINT DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS blacklist (
			group_id TEXT NOT NULL,
			user_jid TEXT NOT NULL,
			reason TEXT DEFAULT '',
			added_by TEXT DEFAULT '',
			added_at BIGINT DEFAULT 0,
			PRIMARY KEY (group_id, user_jid)
		);`,
		`CREATE TABLE IF NOT EXISTS autoreply (
			group_id TEXT NOT NULL,
			trigger_word TEXT NOT NULL,
			response TEXT NOT NULL,
			PRIMARY KEY (group_id, trigger_word)
		);`,
		`CREATE TABLE IF NOT EXISTS agendamentos_fechar (
			group_id TEXT PRIMARY KEY,
			horario_fechar TEXT NOT NULL,
			minutos_abrir INTEGER DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS marriage_proposals (
			to_jid TEXT PRIMARY KEY,
			from_jid TEXT NOT NULL,
			created_at BIGINT DEFAULT 0
		);`,
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS lunar_history (
			id %s,
			chat_id TEXT NOT NULL,
			role TEXT NOT NULL,
			content TEXT NOT NULL,
			created_at BIGINT DEFAULT 0
		);`, idCol),
		`CREATE INDEX IF NOT EXISTS idx_lunar_history_chat ON lunar_history (chat_id, id DESC);`,
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS lunar_memories (
			id %s,
			scope_id TEXT NOT NULL,
			fact TEXT NOT NULL,
			created_at BIGINT DEFAULT 0,
			UNIQUE(scope_id, fact)
		);`, idCol),
		`CREATE INDEX IF NOT EXISTS idx_lunar_memories_scope ON lunar_memories (scope_id);`,
		// Simi: pares pergunta->resposta aprendidos da conversa do grupo.
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS simi_pairs (
			id %s,
			group_id TEXT NOT NULL,
			prompt TEXT NOT NULL,
			reply TEXT NOT NULL,
			created_at BIGINT DEFAULT 0,
			UNIQUE(group_id, prompt, reply)
		);`, idCol),
		`CREATE INDEX IF NOT EXISTS idx_simi_pairs_group ON simi_pairs (group_id, prompt);`,
		// Palavras proibidas por grupo, filtradas antes de chegar na persona.
		`CREATE TABLE IF NOT EXISTS banned_words (
			group_id TEXT NOT NULL,
			word TEXT NOT NULL,
			PRIMARY KEY (group_id, word)
		);`,
		// Campo minado persistido por jogador/grupo para continuar depois.
		`CREATE TABLE IF NOT EXISTS minado_games (
			group_id TEXT NOT NULL,
			user_jid TEXT NOT NULL,
			board TEXT NOT NULL,
			revealed TEXT NOT NULL,
			difficulty TEXT NOT NULL,
			created_at BIGINT DEFAULT 0,
			updated_at BIGINT DEFAULT 0,
			PRIMARY KEY (group_id, user_jid)
		);`,
		// Cavalos e galos: um registro por animal comprado.
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS animals (
			id %s,
			owner_jid TEXT NOT NULL,
			group_id TEXT NOT NULL,
			kind TEXT NOT NULL,
			name TEXT NOT NULL,
			level BIGINT DEFAULT 1,
			xp BIGINT DEFAULT 0,
			energy BIGINT DEFAULT 100,
			health BIGINT DEFAULT 100,
			speed BIGINT DEFAULT 0,
			strength BIGINT DEFAULT 0,
			resistance BIGINT DEFAULT 0,
			buy_value BIGINT DEFAULT 0,
			created_at BIGINT DEFAULT 0
		);`, idCol),
		`CREATE INDEX IF NOT EXISTS idx_animals_owner ON animals (owner_jid, group_id);`,
		// Ranking do gartic por grupo.
		`CREATE TABLE IF NOT EXISTS gartic_scores (
			group_id TEXT NOT NULL,
			user_jid TEXT NOT NULL,
			points BIGINT DEFAULT 0,
			rounds BIGINT DEFAULT 0,
			PRIMARY KEY (group_id, user_jid)
		);`,
		// Recordes de jogos (campo minado, competições de animais).
		`CREATE TABLE IF NOT EXISTS game_records (
			game TEXT NOT NULL,
			game_key TEXT NOT NULL,
			user_jid TEXT NOT NULL,
			score BIGINT DEFAULT 0,
			created_at BIGINT DEFAULT 0,
			PRIMARY KEY (game, game_key, user_jid)
		);`,
	}

	for _, s := range stmts {
		if _, err := d.sql.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func normJID(jid string) string {
	jid = strings.TrimSpace(jid)
	if idx := strings.Index(jid, ":"); idx != -1 {
		if at := strings.Index(jid, "@"); at != -1 {
			jid = jid[:idx] + jid[at:]
		}
	}
	return jid
}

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

// Group Features
func (d *DB) GetGroupFeature(groupID, feature string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var en int
	err := d.queryRow(`SELECT enabled FROM group_features WHERE group_id = ? AND feature = ?`, groupID, feature).Scan(&en)
	if err != nil {
		switch feature {
		case "antidelete", "viewonce", "antiflood", "antitodos":
			return true
		}
		return false
	}
	return en == 1
}

func (d *DB) SetGroupFeature(groupID, feature string, enabled bool) error {
	val := 0
	if enabled {
		val = 1
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO group_features (group_id, feature, enabled) VALUES (?, ?, ?)
		ON CONFLICT(group_id, feature) DO UPDATE SET enabled=excluded.enabled`, groupID, feature, val)
	return err
}

func (d *DB) GetGroupPrefix(groupID string) string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var p string
	_ = d.queryRow(`SELECT prefix FROM group_prefixes WHERE group_id = ?`, groupID).Scan(&p)
	return p
}

func (d *DB) SetGroupPrefix(groupID, prefix string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if prefix == "" {
		_, err := d.exec(`DELETE FROM group_prefixes WHERE group_id = ?`, groupID)
		return err
	}
	_, err := d.exec(`INSERT INTO group_prefixes (group_id, prefix) VALUES (?, ?) ON CONFLICT(group_id) DO UPDATE SET prefix=excluded.prefix`, groupID, prefix)
	return err
}

// Active Groups (Aluguel)
type ActiveGroupInfo struct {
	GroupID     string
	ExpiresAt   int64
	ActivatedBy string
}

func (d *DB) IsRentalRequired() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var v string
	err := d.queryRow(`SELECT v FROM bot_settings WHERE k = 'rental_required'`).Scan(&v)
	if err == sql.ErrNoRows || err != nil {
		return true
	}
	return v != "0"
}

func (d *DB) SetRentalRequired(on bool) error {
	val := "0"
	if on {
		val = "1"
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO bot_settings (k, v) VALUES ('rental_required', ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, val)
	return err
}

func (d *DB) IsGroupActive(groupID string) bool {
	d.mu.RLock()
	var exp int64
	err := d.queryRow(`SELECT expires_at FROM active_groups WHERE group_id = ?`, groupID).Scan(&exp)
	d.mu.RUnlock()
	if err == sql.ErrNoRows {
		return !d.IsRentalRequired()
	}
	if err != nil {
		return false
	}
	if exp == 0 {
		return true
	}
	return exp > time.Now().UnixMilli()
}

func (d *DB) ListActiveGroups() []ActiveGroupInfo {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT group_id, expires_at, activated_by FROM active_groups`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	now := time.Now().UnixMilli()
	var out []ActiveGroupInfo
	for rows.Next() {
		var g ActiveGroupInfo
		if rows.Scan(&g.GroupID, &g.ExpiresAt, &g.ActivatedBy) == nil {
			if g.ExpiresAt == 0 || g.ExpiresAt > now {
				out = append(out, g)
			}
		}
	}
	return out
}

func (d *DB) GetGroupExpiry(groupID string) (exists bool, expiresAt int64) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	err := d.queryRow(`SELECT expires_at FROM active_groups WHERE group_id = ?`, groupID).Scan(&expiresAt)
	if err != nil {
		return false, 0
	}
	return true, expiresAt
}

func (d *DB) ActivateGroup(groupID string, days int, by string) error {
	exp := int64(0)
	if days > 0 {
		exp = time.Now().Add(time.Duration(days) * 24 * time.Hour).UnixMilli()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO active_groups (group_id, expires_at, activated_by) VALUES (?, ?, ?)
		ON CONFLICT(group_id) DO UPDATE SET expires_at=excluded.expires_at, activated_by=excluded.activated_by`, groupID, exp, by)
	return err
}

func (d *DB) DeactivateGroup(groupID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO active_groups (group_id, expires_at, activated_by) VALUES (?, 1, 'disabled')
		ON CONFLICT(group_id) DO UPDATE SET expires_at=1`, groupID)
	return err
}

// Boas-vindas
func (d *DB) IsWelcomeEnabled(groupID string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var ativo int
	err := d.queryRow(`SELECT ativo FROM boas_vindas WHERE group_id = ?`, groupID).Scan(&ativo)
	return err == nil && ativo == 1
}

func (d *DB) SetWelcomeEnabled(groupID string, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO boas_vindas (group_id, ativo) VALUES (?, ?) ON CONFLICT(group_id) DO UPDATE SET ativo=excluded.ativo`, groupID, v)
	return err
}

// Mutes
func (d *DB) IsMuted(groupID, userJID string) bool {
	userJID = normJID(userJID)
	d.mu.RLock()
	var until int64
	err := d.queryRow(`SELECT until_ts FROM mutes WHERE group_id = ? AND user_jid = ?`, groupID, userJID).Scan(&until)
	d.mu.RUnlock()
	if err != nil {
		return false
	}
	if until > 0 && until < time.Now().UnixMilli() {
		_ = d.RemoveMute(groupID, userJID)
		return false
	}
	return true
}

func (d *DB) SetMute(groupID, userJID string, untilTS int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO mutes (group_id, user_jid, until_ts) VALUES (?, ?, ?) ON CONFLICT(group_id, user_jid) DO UPDATE SET until_ts=excluded.until_ts`, groupID, normJID(userJID), untilTS)
	return err
}

func (d *DB) RemoveMute(groupID, userJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM mutes WHERE group_id = ? AND user_jid = ?`, groupID, normJID(userJID))
	return err
}

func (d *DB) ListMutes(groupID string) map[string]int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT user_jid, until_ts FROM mutes WHERE group_id = ?`, groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make(map[string]int64)
	for rows.Next() {
		var j string
		var u int64
		if rows.Scan(&j, &u) == nil {
			out[j] = u
		}
	}
	return out
}

// Warns
func (d *DB) AddWarn(groupID, userJID, reason string) int {
	userJID = normJID(userJID)
	d.mu.Lock()
	defer d.mu.Unlock()
	var count int
	var rJSON string
	err := d.queryRow(`SELECT count, reasons FROM warns WHERE group_id = ? AND user_jid = ?`, groupID, userJID).Scan(&count, &rJSON)
	var reasons []string
	if err == nil {
		_ = json.Unmarshal([]byte(rJSON), &reasons)
	}
	count++
	if reason != "" {
		reasons = append(reasons, reason)
	}
	b, _ := json.Marshal(reasons)
	_, _ = d.exec(`INSERT INTO warns (group_id, user_jid, count, reasons) VALUES (?, ?, ?, ?)
		ON CONFLICT(group_id, user_jid) DO UPDATE SET count=excluded.count, reasons=excluded.reasons`, groupID, userJID, count, string(b))
	return count
}

func (d *DB) RemoveWarn(groupID, userJID string) int {
	userJID = normJID(userJID)
	d.mu.Lock()
	defer d.mu.Unlock()
	var count int
	err := d.queryRow(`SELECT count FROM warns WHERE group_id = ? AND user_jid = ?`, groupID, userJID).Scan(&count)
	if err != nil || count <= 0 {
		return 0
	}
	count--
	if count == 0 {
		_, _ = d.exec(`DELETE FROM warns WHERE group_id = ? AND user_jid = ?`, groupID, userJID)
	} else {
		_, _ = d.exec(`UPDATE warns SET count = ? WHERE group_id = ? AND user_jid = ?`, count, groupID, userJID)
	}
	return count
}

func (d *DB) ListWarns(groupID string) map[string]WarnEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT user_jid, count, reasons FROM warns WHERE group_id = ?`, groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make(map[string]WarnEntry)
	for rows.Next() {
		var j, rJSON string
		var c int
		if rows.Scan(&j, &c, &rJSON) == nil {
			var reasons []string
			_ = json.Unmarshal([]byte(rJSON), &reasons)
			out[j] = WarnEntry{Count: c, Reasons: reasons}
		}
	}
	return out
}

// AFK
func (d *DB) SetAFK(userJID, reason string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO afk (user_jid, reason, since_ts) VALUES (?, ?, ?) ON CONFLICT(user_jid) DO UPDATE SET reason=excluded.reason, since_ts=excluded.since_ts`,
		normJID(userJID), reason, time.Now().UnixMilli())
	return err
}

func (d *DB) GetAFK(userJID string) *AFKEntry {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var e AFKEntry
	err := d.queryRow(`SELECT reason, since_ts FROM afk WHERE user_jid = ?`, normJID(userJID)).Scan(&e.Reason, &e.SinceTS)
	if err != nil {
		return nil
	}
	return &e
}

func (d *DB) ClearAFK(userJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM afk WHERE user_jid = ?`, normJID(userJID))
	return err
}

// Blacklist
func (d *DB) AddBlacklist(groupID, userJID, reason, by string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO blacklist (group_id, user_jid, reason, added_by, added_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(group_id, user_jid) DO UPDATE SET reason=excluded.reason`, groupID, normJID(userJID), reason, by, time.Now().UnixMilli())
	return err
}

func (d *DB) RemoveBlacklist(groupID, userJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM blacklist WHERE group_id = ? AND user_jid = ?`, groupID, normJID(userJID))
	return err
}

func (d *DB) IsBlacklisted(groupID, userJID string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var c int
	_ = d.queryRow(`SELECT COUNT(1) FROM blacklist WHERE (group_id = ? OR group_id = '*') AND user_jid = ?`, groupID, normJID(userJID)).Scan(&c)
	return c > 0
}

func (d *DB) ListBlacklist(groupID string) []string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT user_jid FROM blacklist WHERE group_id = ?`, groupID)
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

// Autoreply
func (d *DB) SetAutoreply(groupID, trigger, response string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO autoreply (group_id, trigger_word, response) VALUES (?, ?, ?)
		ON CONFLICT(group_id, trigger_word) DO UPDATE SET response=excluded.response`, groupID, strings.ToLower(trigger), response)
	return err
}

func (d *DB) DelAutoreply(groupID, trigger string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM autoreply WHERE group_id = ? AND trigger_word = ?`, groupID, strings.ToLower(trigger))
	return err
}

func (d *DB) GetAutoreplies(groupID string) map[string]string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT trigger_word, response FROM autoreply WHERE group_id = ?`, groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var t, r string
		if rows.Scan(&t, &r) == nil {
			out[t] = r
		}
	}
	return out
}

// Simi: aprendizado de pares pergunta->resposta por grupo.
//
// Cada mensagem recebida vira resposta da mensagem anterior do grupo quando o
// autor é outro membro. Isso é o que dá o efeito "o bot fala como o grupo" sem
// depender de modelo nenhum.
func (d *DB) LearnSimiPair(groupID, prompt, reply string) error {
	prompt = strings.TrimSpace(prompt)
	reply = strings.TrimSpace(reply)
	if prompt == "" || reply == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO simi_pairs (group_id, prompt, reply, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(group_id, prompt, reply) DO NOTHING`,
		groupID, strings.ToLower(prompt), reply, time.Now().UnixMilli())
	return err
}

// SimiReplies devolve as respostas conhecidas para um prompt exato.
func (d *DB) SimiReplies(groupID, prompt string) []string {
	prompt = strings.ToLower(strings.TrimSpace(prompt))
	if prompt == "" {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT reply FROM simi_pairs WHERE group_id = ? AND prompt = ? LIMIT 20`, groupID, prompt)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var r string
		if rows.Scan(&r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// SimiSearch faz busca exata, depois parcial, depois por palavra-chave.
func (d *DB) SimiSearch(groupID, text string) string {
	text = strings.ToLower(strings.TrimSpace(text))
	if len([]rune(text)) < 2 {
		return ""
	}
	if replies := d.SimiReplies(groupID, text); len(replies) > 0 {
		return replies[randIndex(len(replies))]
	}

	d.mu.RLock()
	defer d.mu.RUnlock()

	// Parcial: o texto contém um prompt conhecido, ou vice-versa.
	rows, err := d.query(`SELECT prompt, reply FROM simi_pairs WHERE group_id = ? LIMIT 500`, groupID)
	if err != nil {
		return ""
	}
	defer rows.Close()

	type pair struct{ prompt, reply string }
	var pairs []pair
	for rows.Next() {
		var p, r string
		if rows.Scan(&p, &r) == nil {
			pairs = append(pairs, pair{p, r})
		}
	}

	var partial []string
	for _, p := range pairs {
		if len([]rune(p.prompt)) < 3 {
			continue
		}
		if strings.Contains(p.prompt, text) || strings.Contains(text, p.prompt) {
			partial = append(partial, p.reply)
		}
	}
	if len(partial) > 0 {
		return partial[randIndex(len(partial))]
	}

	// Palavra-chave: precisa de pelo menos duas palavras úteis.
	words := strings.Fields(text)
	var keys []string
	for _, w := range words {
		if len([]rune(w)) > 2 {
			keys = append(keys, w)
		}
	}
	if len(keys) < 2 {
		return ""
	}
	var matches []string
	for _, p := range pairs {
		for _, w := range keys {
			if strings.Contains(p.prompt, w) {
				matches = append(matches, p.reply)
				break
			}
		}
	}
	if len(matches) > 0 {
		return matches[randIndex(len(matches))]
	}
	return ""
}

// randIndex picks a uniform index in [0,n) using crypto/rand.
func randIndex(n int) int {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

func (d *DB) CountSimiPairs(groupID string) int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var n int
	_ = d.queryRow(`SELECT COUNT(*) FROM simi_pairs WHERE group_id = ?`, groupID).Scan(&n)
	return n
}

func (d *DB) ClearSimi(groupID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM simi_pairs WHERE group_id = ?`, groupID)
	return err
}

// Palavras proibidas
func (d *DB) AddBannedWord(groupID, word string) error {
	word = strings.ToLower(strings.TrimSpace(word))
	if word == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO banned_words (group_id, word) VALUES (?, ?) ON CONFLICT(group_id, word) DO NOTHING`, groupID, word)
	return err
}

func (d *DB) RemoveBannedWord(groupID, word string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM banned_words WHERE group_id = ? AND word = ?`, groupID, strings.ToLower(strings.TrimSpace(word)))
	return err
}

func (d *DB) ListBannedWords(groupID string) []string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT word FROM banned_words WHERE group_id = ? ORDER BY word`, groupID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var w string
		if rows.Scan(&w) == nil {
			out = append(out, w)
		}
	}
	return out
}

// MatchBannedWord devolve a primeira palavra proibida encontrada no texto.
func (d *DB) MatchBannedWord(groupID, text string) string {
	words := d.ListBannedWords(groupID)
	if len(words) == 0 {
		return ""
	}
	lower := strings.ToLower(text)
	for _, w := range words {
		if strings.Contains(lower, w) {
			return w
		}
	}
	return ""
}

// Agendamentos Fechar
func (d *DB) SetScheduledClose(groupID, horario string, minutosAbrir int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO agendamentos_fechar (group_id, horario_fechar, minutos_abrir) VALUES (?, ?, ?)
		ON CONFLICT(group_id) DO UPDATE SET horario_fechar=excluded.horario_fechar, minutos_abrir=excluded.minutos_abrir`, groupID, horario, minutosAbrir)
	return err
}

func (d *DB) DeleteScheduledClose(groupID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM agendamentos_fechar WHERE group_id = ?`, groupID)
	return err
}

func (d *DB) GetScheduledCloses(horario string) []ScheduledClose {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT group_id, horario_fechar, minutos_abrir FROM agendamentos_fechar WHERE horario_fechar = ?`, horario)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []ScheduledClose
	for rows.Next() {
		var s ScheduledClose
		if rows.Scan(&s.GroupID, &s.HorarioFechar, &s.MinutosAbrir) == nil {
			out = append(out, s)
		}
	}
	return out
}

// Marriage proposals
func (d *DB) SetProposal(fromJID, toJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO marriage_proposals (to_jid, from_jid, created_at) VALUES (?, ?, ?)
		ON CONFLICT(to_jid) DO UPDATE SET from_jid=excluded.from_jid, created_at=excluded.created_at`,
		normJID(toJID), normJID(fromJID), time.Now().UnixMilli())
	return err
}

func (d *DB) GetProposal(toJID string) string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var from string
	_ = d.queryRow(`SELECT from_jid FROM marriage_proposals WHERE to_jid = ?`, normJID(toJID)).Scan(&from)
	return from
}

func (d *DB) ClearProposal(toJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM marriage_proposals WHERE to_jid = ?`, normJID(toJID))
	return err
}

// Lunar persistent conversation history & long-term memories
func (d *DB) GetLunarHistory(chatID string, limit int) []LunarMessage {
	if limit <= 0 {
		limit = 24
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT role, content FROM lunar_history WHERE chat_id = ? ORDER BY id DESC LIMIT ?`, chatID, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var rev []LunarMessage
	for rows.Next() {
		var m LunarMessage
		if rows.Scan(&m.Role, &m.Content) == nil {
			rev = append(rev, m)
		}
	}
	out := make([]LunarMessage, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out
}

func (d *DB) AppendLunarHistory(chatID, role, content string, keepMax int) {
	if strings.TrimSpace(content) == "" {
		return
	}
	if keepMax <= 0 {
		keepMax = 1000000
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.exec(`INSERT INTO lunar_history (chat_id, role, content, created_at) VALUES (?, ?, ?, ?)`,
		chatID, role, content, time.Now().UnixMilli())
	// A DELETE on every message costs more than a few extra rows, so large caps
	// trim in batches. Small caps stay exact so tests and tiny windows behave
	// predictably.
	if keepMax >= 100 {
		d.historyTrimCount++
		if d.historyTrimCount%50 != 0 {
			return
		}
	}
	_, _ = d.exec(`DELETE FROM lunar_history WHERE chat_id = ? AND id NOT IN (SELECT id FROM lunar_history WHERE chat_id = ? ORDER BY id DESC LIMIT ?)`,
		chatID, chatID, keepMax)
}

// LunarHistoryStat is one chat's row count in the history table.
type LunarHistoryStat struct {
	ChatID string
	Count  int64
}

// LunarHistoryStats reports real history growth: total rows plus the biggest
// chats. The old 1M-per-chat cap meant the trim never fired, so this is the
// only way to see whether the table is actually growing.
func (d *DB) LunarHistoryStats(top int) (total int64, chats []LunarHistoryStat, err error) {
	if top <= 0 {
		top = 10
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if err = d.queryRow(`SELECT COUNT(*) FROM lunar_history`).Scan(&total); err != nil {
		return 0, nil, err
	}
	rows, err := d.query(`SELECT chat_id, COUNT(*) AS n FROM lunar_history GROUP BY chat_id ORDER BY n DESC LIMIT ?`, top)
	if err != nil {
		return total, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s LunarHistoryStat
		if err := rows.Scan(&s.ChatID, &s.Count); err != nil {
			return total, chats, err
		}
		chats = append(chats, s)
	}
	return total, chats, rows.Err()
}

func (d *DB) ClearLunarHistory(chatID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM lunar_history WHERE chat_id = ?`, chatID)
	return err
}

func (d *DB) AddLunarMemory(scopeID, fact string) error {
	fact = strings.TrimSpace(fact)
	if scopeID == "" || fact == "" {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO lunar_memories (scope_id, fact, created_at) VALUES (?, ?, ?) ON CONFLICT(scope_id, fact) DO NOTHING`,
		scopeID, fact, time.Now().UnixMilli())
	if err == nil {
		_, _ = d.exec(`DELETE FROM lunar_memories WHERE scope_id = ? AND id NOT IN (SELECT id FROM lunar_memories WHERE scope_id = ? ORDER BY id DESC LIMIT 2000)`,
			scopeID, scopeID)
	}
	return err
}

func (d *DB) GetLunarMemories(scopeID string, limit int) []string {
	if scopeID == "" {
		return nil
	}
	if limit <= 0 {
		limit = 2000
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT fact FROM lunar_memories WHERE scope_id = ? ORDER BY id DESC LIMIT ?`, scopeID, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var f string
		if rows.Scan(&f) == nil && f != "" {
			out = append(out, f)
		}
	}
	return out
}

// SpendCoins deducts amount only if the balance covers it. It is a single
// conditional UPDATE so two concurrent charges cannot both pass the check.
func (d *DB) SpendCoins(jid string, amount int64) (int64, bool) {
	jid = d.resolveIdentity(jid)
	if amount <= 0 {
		return d.GetUser(jid).Coins, true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.exec(`UPDATE users SET coins = coins - ? WHERE jid = ? AND coins >= ?`, amount, jid, amount)
	if err != nil {
		return 0, false
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return 0, false
	}
	var bal int64
	_ = d.queryRow(`SELECT coins FROM users WHERE jid = ?`, jid).Scan(&bal)
	return bal, true
}

// MinadoGame is one persisted campo-minado board.
type MinadoGame struct {
	GroupID    string
	UserJID    string
	Board      string
	Revealed   string
	Difficulty string
	CreatedAt  int64
	UpdatedAt  int64
}

func (d *DB) SaveMinadoGame(g *MinadoGame) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`INSERT INTO minado_games (group_id, user_jid, board, revealed, difficulty, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(group_id, user_jid) DO UPDATE SET
			board=excluded.board, revealed=excluded.revealed,
			difficulty=excluded.difficulty, updated_at=excluded.updated_at`,
		g.GroupID, normJID(g.UserJID), g.Board, g.Revealed, g.Difficulty, g.CreatedAt, g.UpdatedAt)
	return err
}

func (d *DB) GetMinadoGame(groupID, userJID string) *MinadoGame {
	d.mu.RLock()
	defer d.mu.RUnlock()
	g := &MinadoGame{}
	err := d.queryRow(`SELECT group_id, user_jid, board, revealed, difficulty, created_at, updated_at
		FROM minado_games WHERE group_id = ? AND user_jid = ?`, groupID, normJID(userJID)).
		Scan(&g.GroupID, &g.UserJID, &g.Board, &g.Revealed, &g.Difficulty, &g.CreatedAt, &g.UpdatedAt)
	if err != nil {
		return nil
	}
	return g
}

func (d *DB) DeleteMinadoGame(groupID, userJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM minado_games WHERE group_id = ? AND user_jid = ?`, groupID, normJID(userJID))
	return err
}

// Animal is a horse or rooster owned by a player.
type Animal struct {
	ID         int64
	OwnerJID   string
	GroupID    string
	Kind       string
	Name       string
	Level      int64
	XP         int64
	Energy     int64
	Health     int64
	Speed      int64
	Strength   int64
	Resistance int64
	BuyValue   int64
	CreatedAt  int64
}

func (d *DB) CreateAnimal(a *Animal) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.isPostgres {
		var id int64
		err := d.queryRow(`INSERT INTO animals (owner_jid, group_id, kind, name, level, xp, energy, health, speed, strength, resistance, buy_value, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`,
			normJID(a.OwnerJID), a.GroupID, a.Kind, a.Name, a.Level, a.XP, a.Energy, a.Health,
			a.Speed, a.Strength, a.Resistance, a.BuyValue, a.CreatedAt).Scan(&id)
		return id, err
	}
	res, err := d.exec(`INSERT INTO animals (owner_jid, group_id, kind, name, level, xp, energy, health, speed, strength, resistance, buy_value, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		normJID(a.OwnerJID), a.GroupID, a.Kind, a.Name, a.Level, a.XP, a.Energy, a.Health,
		a.Speed, a.Strength, a.Resistance, a.BuyValue, a.CreatedAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func scanAnimal(row interface{ Scan(...any) error }) *Animal {
	a := &Animal{}
	err := row.Scan(&a.ID, &a.OwnerJID, &a.GroupID, &a.Kind, &a.Name, &a.Level, &a.XP,
		&a.Energy, &a.Health, &a.Speed, &a.Strength, &a.Resistance, &a.BuyValue, &a.CreatedAt)
	if err != nil {
		return nil
	}
	return a
}

const animalCols = `id, owner_jid, group_id, kind, name, level, xp, energy, health, speed, strength, resistance, buy_value, created_at`

func (d *DB) ListAnimals(ownerJID, groupID, kind string) []*Animal {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT `+animalCols+` FROM animals WHERE owner_jid = ? AND group_id = ? AND kind = ? ORDER BY level DESC, id ASC`,
		normJID(ownerJID), groupID, kind)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*Animal
	for rows.Next() {
		if a := scanAnimal(rows); a != nil {
			out = append(out, a)
		}
	}
	return out
}

func (d *DB) GetAnimal(id, ownerJID string) *Animal {
	d.mu.RLock()
	defer d.mu.RUnlock()
	row := d.queryRow(`SELECT `+animalCols+` FROM animals WHERE id = ? AND owner_jid = ?`, id, normJID(ownerJID))
	return scanAnimal(row)
}

func (d *DB) UpdateAnimal(a *Animal) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`UPDATE animals SET name=?, level=?, xp=?, energy=?, health=?, speed=?, strength=?, resistance=? WHERE id = ? AND owner_jid = ?`,
		a.Name, a.Level, a.XP, a.Energy, a.Health, a.Speed, a.Strength, a.Resistance, a.ID, normJID(a.OwnerJID))
	return err
}

func (d *DB) DeleteAnimal(id, ownerJID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.exec(`DELETE FROM animals WHERE id = ? AND owner_jid = ?`, id, normJID(ownerJID))
	return err
}

// GarticScore is one player's accumulated gartic points in a group.
type GarticScore struct {
	UserJID string
	Points  int64
	Rounds  int64
}

func (d *DB) AddGarticPoints(groupID, userJID string, points int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.exec(`INSERT INTO gartic_scores (group_id, user_jid, points, rounds) VALUES (?, ?, ?, 1)
		ON CONFLICT(group_id, user_jid) DO UPDATE SET points = gartic_scores.points + excluded.points, rounds = gartic_scores.rounds + 1`,
		groupID, normJID(userJID), points)
}

func (d *DB) GarticTop(groupID string, limit int) []*GarticScore {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT user_jid, points, rounds FROM gartic_scores WHERE group_id = ? ORDER BY points DESC LIMIT ?`, groupID, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*GarticScore
	for rows.Next() {
		s := &GarticScore{}
		if rows.Scan(&s.UserJID, &s.Points, &s.Rounds) == nil {
			out = append(out, s)
		}
	}
	return out
}

// GameRecord keeps the best score per game/key/player.
func (d *DB) SetGameRecord(game, key, userJID string, score int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, _ = d.exec(`INSERT INTO game_records (game, game_key, user_jid, score, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(game, game_key, user_jid) DO UPDATE SET
			score = CASE WHEN excluded.score > game_records.score THEN excluded.score ELSE game_records.score END,
			created_at = CASE WHEN excluded.score > game_records.score THEN excluded.created_at ELSE game_records.created_at END`,
		game, key, normJID(userJID), score, time.Now().UnixMilli())
}

type GameRecord struct {
	UserJID string
	Score   int64
}

func (d *DB) TopGameRecords(game, key string, limit int) []*GameRecord {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT user_jid, score FROM game_records WHERE game = ? AND game_key = ? ORDER BY score DESC LIMIT ?`, game, key, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*GameRecord
	for rows.Next() {
		r := &GameRecord{}
		if rows.Scan(&r.UserJID, &r.Score) == nil {
			out = append(out, r)
		}
	}
	return out
}

func (d *DB) DeleteLunarMemory(scopeID, match string) (int64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if strings.TrimSpace(match) == "" {
		res, err := d.exec(`DELETE FROM lunar_memories WHERE scope_id = ?`, scopeID)
		if err != nil {
			return 0, err
		}
		return res.RowsAffected()
	}
	res, err := d.exec(`DELETE FROM lunar_memories WHERE scope_id = ? AND LOWER(fact) LIKE LOWER(?)`, scopeID, "%"+strings.TrimSpace(match)+"%")
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
