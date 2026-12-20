package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"math/big"
	"strings"
	"time"
)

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
