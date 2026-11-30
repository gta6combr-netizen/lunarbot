package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Identidade canônica.
//
// O WhatsApp entrega boa parte das mensagens de grupo com um LID
// (<digits>@lid) como remetente e só às vezes manda o número de telefone
// pareado. Chavear users/economy pelo endereço que chegou primeiro dá duas
// linhas para a mesma pessoa (e duas entradas no .rank). identity_map guarda
// todo par LID<->PN aprendido e MergeIdentity absorve as linhas já existentes
// na linha de telefone.

const (
	lidServer = "lid"
	pnServer  = "s.whatsapp.net"
)

// IdentityPair é um par LID<->PN aprendido.
type IdentityPair struct {
	LID string
	PN  string
}

func splitUserServer(jid string) (user, server string) {
	jid = normJID(jid)
	if at := strings.Index(jid, "@"); at != -1 {
		return jid[:at], jid[at+1:]
	}
	return jid, ""
}

// normLID devolve "<user>@lid" para um LID e "" para qualquer outro endereço.
func normLID(jid string) string {
	user, server := splitUserServer(jid)
	if user == "" || server != lidServer {
		return ""
	}
	return user + "@" + lidServer
}

// normPN devolve "<user>@s.whatsapp.net" para um telefone e "" caso contrário.
func normPN(jid string) string {
	user, server := splitUserServer(jid)
	if user == "" || server != pnServer {
		return ""
	}
	return user + "@" + pnServer
}

// LearnIdentity grava o par LID->PN e informa se o mapeamento mudou, para o
// chamador só pagar o custo do merge quando há algo novo.
func (d *DB) LearnIdentity(lid, pn string) bool {
	lid = normLID(lid)
	pn = normPN(pn)
	if lid == "" || pn == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var current string
	err := d.queryRow(`SELECT pn FROM identity_map WHERE lid = ?`, lid).Scan(&current)
	if err == nil && current == pn {
		return false
	}
	_, _ = d.exec(`INSERT INTO identity_map (lid, pn, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(lid) DO UPDATE SET pn = excluded.pn, updated_at = excluded.updated_at`,
		lid, pn, time.Now().UnixMilli())
	return true
}

// PNForLID devolve o telefone aprendido para um LID, ou "".
func (d *DB) PNForLID(lid string) string {
	lid = normLID(lid)
	if lid == "" {
		return ""
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	var pn string
	if err := d.queryRow(`SELECT pn FROM identity_map WHERE lid = ?`, lid).Scan(&pn); err != nil {
		return ""
	}
	return pn
}

// IdentityPairs lista todos os pares LID<->PN aprendidos.
func (d *DB) IdentityPairs() []IdentityPair {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT lid, pn FROM identity_map`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []IdentityPair
	for rows.Next() {
		var p IdentityPair
		if err := rows.Scan(&p.LID, &p.PN); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// LIDsWithRecords lista identidades LID que ainda têm economia gravada: são
// exatamente as que valem resolver no boot para juntar duplicados antigos.
func (d *DB) LIDsWithRecords() []string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	rows, err := d.query(`SELECT jid FROM users WHERE jid LIKE '%@lid'
		UNION SELECT jid FROM economy WHERE jid LIKE '%@lid'`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var jid string
		if err := rows.Scan(&jid); err == nil {
			out = append(out, jid)
		}
	}
	return out
}

// resolveIdentity troca um LID pelo telefone pareado que já aprendemos, para
// que qualquer comando que receba uma menção em LID caia na mesma linha de
// economia do dono da conta. Não deve ser chamada com d.mu em mãos.
func (d *DB) resolveIdentity(jid string) string {
	jid = normJID(jid)
	if normLID(jid) == "" {
		return jid
	}
	if pn := d.PNForLID(jid); pn != "" {
		return pn
	}
	return jid
}

// groupedMove descreve uma tabela chaveada por um JID de usuário e, quando
// existe, pelas colunas que formam a chave composta (grupo, jogo, etc).
type groupedMove struct {
	table    string
	jidCol   string
	groupCol []string
}

// Tabelas cuja linha pertence a uma identidade e cuja chave (grupo+jid) não
// pode ter duas linhas: a linha LID é descartada quando a do PN já existe.
var identityKeyedTables = []groupedMove{
	{table: "mutes", jidCol: "user_jid", groupCol: []string{"group_id"}},
	{table: "blacklist", jidCol: "user_jid", groupCol: []string{"group_id"}},
	{table: "minado_games", jidCol: "user_jid", groupCol: []string{"group_id"}},
	{table: "gartic_scores", jidCol: "user_jid", groupCol: []string{"group_id"}},
	{table: "game_records", jidCol: "user_jid", groupCol: []string{"game", "game_key"}},
}

// Tabelas que só referenciam a identidade, sem unicidade por jid: basta
// reapontar a coluna.
var identityRelabelTables = []groupedMove{
	{table: "animals", jidCol: "owner_jid"},
	{table: "marriage_proposals", jidCol: "from_jid"},
}

// MergeIdentity absorve nas linhas do PN tudo que está gravado no LID: soma os
// contadores que acumulam (XP, moedas, vitórias/derrotas) e mantém o melhor do
// resto. É idempotente: repetir o par não altera mais nada.
func (d *DB) MergeIdentity(lid, pn string) error {
	lid = normLID(lid)
	pn = normPN(pn)
	if lid == "" || pn == "" || lid == pn {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	// Consolidação também é fonte de verdade do par: quem une, aprende.
	_, _ = d.exec(`INSERT INTO identity_map (lid, pn, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(lid) DO UPDATE SET pn = excluded.pn, updated_at = excluded.updated_at`,
		lid, pn, time.Now().UnixMilli())

	// users: soma os contadores voláteis e preserva o que só uma das linhas tem.
	if _, err := d.exec(`INSERT INTO users (jid, nome, coins, xp, level, daily, wins, losses, achievements, inventory, spouse, married_at, created_at)
		SELECT ?, nome, coins, xp, level, daily, wins, losses, achievements, inventory, spouse, married_at, created_at
			FROM users WHERE jid = ?
		ON CONFLICT(jid) DO UPDATE SET
			nome = CASE WHEN excluded.nome <> '' THEN excluded.nome ELSE users.nome END,
			coins = users.coins + excluded.coins,
			xp = users.xp + excluded.xp,
			level = CASE WHEN excluded.level > users.level THEN excluded.level ELSE users.level END,
			daily = CASE WHEN excluded.daily > users.daily THEN excluded.daily ELSE users.daily END,
			wins = users.wins + excluded.wins,
			losses = users.losses + excluded.losses,
			achievements = CASE WHEN excluded.achievements NOT IN ('', '[]') THEN excluded.achievements ELSE users.achievements END,
			inventory = CASE WHEN excluded.inventory NOT IN ('', '[]') THEN excluded.inventory ELSE users.inventory END,
			spouse = CASE WHEN excluded.spouse <> '' THEN excluded.spouse ELSE users.spouse END,
			married_at = CASE WHEN excluded.married_at > 0 THEN excluded.married_at ELSE users.married_at END,
			created_at = CASE WHEN users.created_at = 0 THEN excluded.created_at ELSE users.created_at END`,
		pn, lid); err != nil {
		return err
	}
	if _, err := d.exec(`DELETE FROM users WHERE jid = ?`, lid); err != nil {
		return err
	}

	// economy: mesma agregação, uma linha por escopo.
	if _, err := d.exec(`INSERT INTO economy (scope_id, jid, coins, xp, level, daily, wins, losses)
		SELECT scope_id, ?, coins, xp, level, daily, wins, losses FROM economy WHERE jid = ?
		ON CONFLICT(scope_id, jid) DO UPDATE SET
			coins = economy.coins + excluded.coins,
			xp = economy.xp + excluded.xp,
			level = CASE WHEN excluded.level > economy.level THEN excluded.level ELSE economy.level END,
			daily = CASE WHEN excluded.daily > economy.daily THEN excluded.daily ELSE economy.daily END,
			wins = economy.wins + excluded.wins,
			losses = economy.losses + excluded.losses`,
		pn, lid); err != nil {
		return err
	}
	if _, err := d.exec(`DELETE FROM economy WHERE jid = ?`, lid); err != nil {
		return err
	}

	// afk: mantém o registro mais recente.
	var afkReason string
	var afkSince int64
	if err := d.queryRow(`SELECT reason, since_ts FROM afk WHERE user_jid = ?`, lid).Scan(&afkReason, &afkSince); err == nil {
		var pnSince int64
		if err := d.queryRow(`SELECT since_ts FROM afk WHERE user_jid = ?`, pn).Scan(&pnSince); err == sql.ErrNoRows || pnSince < afkSince {
			_, _ = d.exec(`INSERT INTO afk (user_jid, reason, since_ts) VALUES (?, ?, ?)
				ON CONFLICT(user_jid) DO UPDATE SET reason = excluded.reason, since_ts = excluded.since_ts`,
				pn, afkReason, afkSince)
		}
		_, _ = d.exec(`DELETE FROM afk WHERE user_jid = ?`, lid)
	}

	// premium: fica com a validade mais distante.
	var lidExp int64
	if err := d.queryRow(`SELECT expires_at FROM premium_users WHERE jid = ?`, lid).Scan(&lidExp); err == nil {
		var pnExp int64
		if err := d.queryRow(`SELECT expires_at FROM premium_users WHERE jid = ?`, pn).Scan(&pnExp); err != nil || lidExp > pnExp {
			_, _ = d.exec(`INSERT INTO premium_users (jid, expires_at) VALUES (?, ?)
				ON CONFLICT(jid) DO UPDATE SET expires_at = excluded.expires_at`, pn, lidExp)
		}
		_, _ = d.exec(`DELETE FROM premium_users WHERE jid = ?`, lid)
	}

	// donos: o privilégio acompanha a pessoa.
	_, _ = d.exec(`INSERT INTO donos (jid) SELECT ? FROM donos WHERE jid = ? ON CONFLICT(jid) DO NOTHING`, pn, lid)
	_, _ = d.exec(`DELETE FROM donos WHERE jid = ?`, lid)

	// warns: soma as advertências de cada grupo e une os motivos.
	if rows, err := d.query(`SELECT group_id, count, reasons FROM warns WHERE user_jid = ?`, lid); err == nil {
		type pendingWarn struct {
			group   string
			count   int
			reasons []string
		}
		var pending []pendingWarn
		for rows.Next() {
			var group, reasonsJSON string
			var count int
			if err := rows.Scan(&group, &count, &reasonsJSON); err == nil {
				var reasons []string
				_ = json.Unmarshal([]byte(reasonsJSON), &reasons)
				pending = append(pending, pendingWarn{group: group, count: count, reasons: reasons})
			}
		}
		rows.Close()
		for _, w := range pending {
			reasons := w.reasons
			count := w.count
			var pnReasonsJSON string
			var pnCount int
			if err := d.queryRow(`SELECT count, reasons FROM warns WHERE group_id = ? AND user_jid = ?`, w.group, pn).
				Scan(&pnCount, &pnReasonsJSON); err == nil {
				count += pnCount
				var extra []string
				_ = json.Unmarshal([]byte(pnReasonsJSON), &extra)
				reasons = unionStrings(extra, reasons)
			}
			payload, _ := json.Marshal(reasons)
			_, _ = d.exec(`INSERT INTO warns (group_id, user_jid, count, reasons) VALUES (?, ?, ?, ?)
				ON CONFLICT(group_id, user_jid) DO UPDATE SET count = excluded.count, reasons = excluded.reasons`,
				w.group, pn, count, string(payload))
		}
		_, _ = d.exec(`DELETE FROM warns WHERE user_jid = ?`, lid)
	}

	// Tabelas com chave composta: descarta a linha LID quando a do PN existe.
	for _, m := range identityKeyedTables {
		cond := make([]string, len(m.groupCol))
		for i, col := range m.groupCol {
			cond[i] = fmt.Sprintf("k.%s = t.%s", col, col)
		}
		del := fmt.Sprintf(`DELETE FROM %s AS t WHERE t.%s = ? AND EXISTS (SELECT 1 FROM %s k WHERE %s AND k.%s = ?)`,
			m.table, m.jidCol, m.table, strings.Join(cond, " AND "), m.jidCol)
		if _, err := d.exec(del, lid, pn); err != nil {
			return err
		}
		upd := fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s = ?`, m.table, m.jidCol, m.jidCol)
		if _, err := d.exec(upd, pn, lid); err != nil {
			return err
		}
	}

	// Tabelas que apenas referenciam a identidade.
	for _, m := range identityRelabelTables {
		upd := fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s = ?`, m.table, m.jidCol, m.jidCol)
		if _, err := d.exec(upd, pn, lid); err != nil {
			return err
		}
	}
	_, _ = d.exec(`DELETE FROM marriage_proposals AS t WHERE t.to_jid = ? AND EXISTS (SELECT 1 FROM marriage_proposals k WHERE k.to_jid = ?)`, lid, pn)
	_, _ = d.exec(`UPDATE marriage_proposals SET to_jid = ? WHERE to_jid = ?`, pn, lid)

	return nil
}

// unionStrings devolve a união preservando a ordem, sem repetir valores.
func unionStrings(lists ...[]string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, list := range lists {
		for _, v := range list {
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
