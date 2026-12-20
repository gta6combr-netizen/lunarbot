package db

import (
	"database/sql"
	"fmt"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
	"nyxbot-go/internal/logger"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
	res, err := d.sql.Exec(d.rebind(q), args...)
	if err != nil {
		// Toda escrita passa por aqui: logar evita perda silenciosa de dados
		// quando os chamadores ignoram o erro (_ = d.exec / _ = d.SaveUser).
		logger.Yellow("[DB] exec falhou: %v | %.100s", err, q)
	}
	return res, err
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
