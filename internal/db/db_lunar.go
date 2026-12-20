package db

import (
	"fmt"
	"strings"
	"time"
)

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

// ClearLunarContext resets only this chat's conversation history and shared
// memories. User-scoped memories and unrelated group data remain untouched.
func (d *DB) ClearLunarContext(chatID string) (historyDeleted, memoriesDeleted int64, err error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return 0, 0, fmt.Errorf("chat ID is required")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.sql.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	historyResult, err := tx.Exec(d.rebind(`DELETE FROM lunar_history WHERE chat_id = ?`), chatID)
	if err != nil {
		return 0, 0, err
	}
	historyDeleted, err = historyResult.RowsAffected()
	if err != nil {
		return 0, 0, err
	}

	memoryResult, err := tx.Exec(d.rebind(`DELETE FROM lunar_memories WHERE scope_id = ?`), "chat:"+chatID)
	if err != nil {
		return 0, 0, err
	}
	memoriesDeleted, err = memoryResult.RowsAffected()
	if err != nil {
		return 0, 0, err
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return historyDeleted, memoriesDeleted, nil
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
