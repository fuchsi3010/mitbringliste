package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var validSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

type Store struct {
	db *sql.DB
}

type Party struct {
	ID         int64    `json:"id"`
	Slug       string   `json:"slug"`
	Title      string   `json:"title"`
	Subtitle   string   `json:"subtitle"`
	Notice     string   `json:"notice"`
	Guests     []string `json:"guests"`
	Categories []string `json:"categories"`
	Unlisted   bool     `json:"unlisted"`
	CreatedAt  string   `json:"created_at"`
}

type PartySummary struct {
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Subtitle    string `json:"subtitle"`
	Unlisted    bool   `json:"unlisted"`
	GuestsCount int    `json:"guests_count"`
	TotalBasics int    `json:"total_basics"`
	OpenBasics  int    `json:"open_basics"`
	ClaimsCount int    `json:"claims_count"`
	CreatedAt   string `json:"created_at"`
}

type Claim struct {
	ID        int64  `json:"id"`
	ItemID    int64  `json:"item_id"`
	Person    string `json:"person"`
	Qty       int    `json:"qty"`
	Note      string `json:"note"`
	CreatedAt string `json:"created_at"`
}

type Item struct {
	ID        int64   `json:"id"`
	PartyID   int64   `json:"party_id"`
	Category  string  `json:"category"`
	Name      string  `json:"name"`
	Note      string  `json:"note"`
	Needed    int     `json:"needed"`
	IsBasic   bool    `json:"is_basic"`
	CreatedAt string  `json:"created_at"`
	Claims    []Claim `json:"claims"`
}

func slugify(s string) string {
	r := strings.NewReplacer(
		"ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss",
		"Ä", "ae", "Ö", "oe", "Ü", "ue",
	)
	s = strings.ToLower(r.Replace(strings.TrimSpace(s)))
	var b strings.Builder
	prevDash := false
	for _, ch := range s {
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			b.WriteRune(ch)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
		if b.Len() >= 56 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "party"
	}
	return out
}

func OpenStore(dbPath string) (*Store, error) {
	dir := filepath.Dir(dbPath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}

	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

func (s *Store) VacuumInto(dstPath string) error {
	_, err := s.db.Exec(`VACUUM INTO ?`, dstPath)
	return err
}

func (s *Store) RestoreFromFile(srcPath string) error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS restore_src`, srcPath); err != nil {
		return fmt.Errorf("attach backup: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(ctx, `DETACH DATABASE restore_src`)
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmts := []string{
		`DELETE FROM claims`,
		`DELETE FROM items`,
		`DELETE FROM parties`,
		`DELETE FROM meta`,
		`INSERT INTO meta (key, value) SELECT key, value FROM restore_src.meta`,
		`INSERT INTO parties (id, slug, title, subtitle, notice, guests_json, cats_json, unlisted, created_at)
		 SELECT id, slug, title, subtitle, notice, guests_json, cats_json, unlisted, created_at FROM restore_src.parties`,
		`INSERT INTO items (id, party_id, category, name, note, needed, is_basic, created_at)
		 SELECT id, party_id, category, name, note, needed, is_basic, created_at FROM restore_src.items`,
		`INSERT INTO claims (id, item_id, person, qty, note, created_at)
		 SELECT id, item_id, person, qty, note, created_at FROM restore_src.claims`,
	}
	for _, stmt := range stmts {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("restore statement %q: %w", stmt, err)
		}
	}
	return tx.Commit()
}

func (s *Store) migrate() error {
	const base = `
CREATE TABLE IF NOT EXISTS meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS parties (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	slug        TEXT    NOT NULL UNIQUE,
	title       TEXT    NOT NULL,
	subtitle    TEXT    NOT NULL DEFAULT '',
	notice      TEXT    NOT NULL DEFAULT '',
	guests_json TEXT    NOT NULL DEFAULT '[]',
	cats_json   TEXT    NOT NULL DEFAULT '[]',
	unlisted    INTEGER NOT NULL DEFAULT 0,
	created_at  TEXT    NOT NULL
);
`
	if _, err := s.db.Exec(base); err != nil {
		return err
	}

	if hasNotice, err := s.columnExists("parties", "notice"); err == nil && !hasNotice {
		if _, err := s.db.Exec(`ALTER TABLE parties ADD COLUMN notice TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}

	// Check if a legacy single-party `items` table exists without `party_id`.
	hasItems, err := s.tableExists("items")
	if err != nil {
		return err
	}
	if hasItems {
		hasPartyID, err := s.columnExists("items", "party_id")
		if err != nil {
			return err
		}
		if !hasPartyID {
			if err := s.migrateLegacySingleParty(); err != nil {
				return fmt.Errorf("migrate legacy single-party db: %w", err)
			}
			return nil
		}
	}

	const tables = `
CREATE TABLE IF NOT EXISTS items (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	party_id   INTEGER NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
	category   TEXT    NOT NULL,
	name       TEXT    NOT NULL,
	note       TEXT    NOT NULL DEFAULT '',
	needed     INTEGER NOT NULL DEFAULT 1,
	is_basic   INTEGER NOT NULL DEFAULT 0,
	created_at TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS claims (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	item_id    INTEGER NOT NULL REFERENCES items(id) ON DELETE CASCADE,
	person     TEXT    NOT NULL,
	qty        INTEGER NOT NULL DEFAULT 1,
	note       TEXT    NOT NULL DEFAULT '',
	created_at TEXT    NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_items_party_id ON items(party_id);
CREATE INDEX IF NOT EXISTS idx_claims_item_id ON claims(item_id);
`
	_, err = s.db.Exec(tables)
	return err
}

func (s *Store) tableExists(name string) (bool, error) {
	var found string
	err := s.db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Store) columnExists(table, col string) (bool, error) {
	rows, err := s.db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) migrateLegacySingleParty() error {
	hasSettings, err := s.tableExists("settings")
	if err != nil {
		return err
	}

	// Disable FK enforcement during table rebuild.
	if _, err := s.db.Exec(`PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() { _, _ = s.db.Exec(`PRAGMA foreign_keys = ON`) }()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	title := "Silvester 2026"
	subtitle := "Fondue, Raclette & Mitbringliste"
	guestsJSON := "[]"
	catsJSON := `["Geräte & Basics","Raclette","Fondue","Beilagen & Saucen","Getränke","Nachtisch"]`

	if hasSettings {
		rows, err := tx.Query(`SELECT key, value FROM settings`)
		if err == nil {
			for rows.Next() {
				var k, v string
				if rows.Scan(&k, &v) == nil {
					switch k {
					case "title":
						if v != "" {
							title = v
						}
					case "subtitle":
						subtitle = v
					case "guests":
						if v != "" {
							guestsJSON = v
						}
					case "categories":
						if v != "" {
							catsJSON = v
						}
					}
				}
			}
			rows.Close()
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	slug := slugify(title)
	res, err := tx.Exec(
		`INSERT INTO parties (slug, title, subtitle, guests_json, cats_json, unlisted, created_at) VALUES (?, ?, ?, ?, ?, 0, ?)`,
		slug, title, subtitle, guestsJSON, catsJSON, now,
	)
	if err != nil {
		return err
	}
	partyID, err := res.LastInsertId()
	if err != nil {
		return err
	}

	if _, err := tx.Exec(`
		CREATE TABLE items_new (
			id         INTEGER PRIMARY KEY AUTOINCREMENT,
			party_id   INTEGER NOT NULL REFERENCES parties(id) ON DELETE CASCADE,
			category   TEXT    NOT NULL,
			name       TEXT    NOT NULL,
			note       TEXT    NOT NULL DEFAULT '',
			needed     INTEGER NOT NULL DEFAULT 1,
			is_basic   INTEGER NOT NULL DEFAULT 0,
			created_at TEXT    NOT NULL
		);
		INSERT INTO items_new (id, party_id, category, name, note, needed, is_basic, created_at)
		SELECT id, ?, category, name, note, needed, is_basic, created_at FROM items;
		DROP TABLE items;
		ALTER TABLE items_new RENAME TO items;
		CREATE INDEX IF NOT EXISTS idx_items_party_id ON items(party_id);
		CREATE INDEX IF NOT EXISTS idx_claims_item_id ON claims(item_id);
		DROP TABLE IF EXISTS settings;
		INSERT OR REPLACE INTO meta (key, value) VALUES ('bootstrapped', '1');
	`, partyID); err != nil {
		return err
	}

	return tx.Commit()
}

// BootstrapDefaultParty seeds the initial party from env config once on a fresh database.
func (s *Store) BootstrapDefaultParty(cfg Config) error {
	var done string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'bootstrapped'`).Scan(&done)
	if err == nil {
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	// If parties already exist (e.g. via migration), just mark bootstrapped.
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM parties`).Scan(&count); err == nil && count > 0 {
		_, err = s.db.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('bootstrapped', '1')`)
		return err
	}

	slug := cfg.EventSlug
	if slug == "" {
		slug = slugify(cfg.EventTitle)
	}
	party, err := s.CreateParty(slug, cfg.EventTitle, cfg.EventSubtitle, "", cfg.Guests, cfg.Categories, false)
	if err != nil {
		return err
	}

	if strings.TrimSpace(cfg.SeedItems) != "" {
		fallbackCat := "Basics"
		if len(party.Categories) > 0 {
			fallbackCat = party.Categories[0]
		}
		if err := s.seedPartyItems(party.ID, cfg.SeedItems, fallbackCat); err != nil {
			return err
		}
	}

	_, err = s.db.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('bootstrapped', '1')`)
	return err
}

func (s *Store) seedPartyItems(partyID int64, seedSpec, fallbackCategory string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	for _, entry := range strings.Split(seedSpec, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.Split(entry, "|")
		cat := fallbackCategory
		name := ""
		needed := 1
		note := ""

		switch len(parts) {
		case 1:
			name = strings.TrimSpace(parts[0])
		case 2:
			cat = strings.TrimSpace(parts[0])
			name = strings.TrimSpace(parts[1])
		case 3:
			cat = strings.TrimSpace(parts[0])
			name = strings.TrimSpace(parts[1])
			if n, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil && n > 0 {
				needed = n
			}
		default:
			cat = strings.TrimSpace(parts[0])
			name = strings.TrimSpace(parts[1])
			if n, err := strconv.Atoi(strings.TrimSpace(parts[2])); err == nil && n > 0 {
				needed = n
			}
			note = strings.TrimSpace(parts[3])
		}
		if name == "" {
			continue
		}
		if cat == "" {
			cat = fallbackCategory
		}
		if _, err := tx.Exec(
			`INSERT INTO items (party_id, category, name, note, needed, is_basic, created_at) VALUES (?, ?, ?, ?, ?, 1, ?)`,
			partyID, cat, name, note, needed, now,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- Parties ---

func (s *Store) uniqueSlug(desired string) (string, error) {
	base := slugify(desired)
	cand := base
	for i := 2; i <= 99; i++ {
		var exists int
		err := s.db.QueryRow(`SELECT 1 FROM parties WHERE slug = ?`, cand).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return cand, nil
		}
		if err != nil {
			return "", err
		}
		cand = fmt.Sprintf("%s-%d", base, i)
	}
	return fmt.Sprintf("%s-%d", base, time.Now().Unix()%10000), nil
}

func (s *Store) CreateParty(desiredSlug, title, subtitle, notice string, guests, categories []string, unlisted bool) (Party, error) {
	if guests == nil {
		guests = []string{}
	}
	if len(categories) == 0 {
		categories = []string{"Geräte & Basics", "Essen", "Beilagen & Saucen", "Getränke", "Nachtisch"}
	}
	if desiredSlug == "" {
		desiredSlug = title
	}
	slug, err := s.uniqueSlug(desiredSlug)
	if err != nil {
		return Party{}, err
	}
	guestsJSON, err := json.Marshal(guests)
	if err != nil {
		return Party{}, err
	}
	catsJSON, err := json.Marshal(categories)
	if err != nil {
		return Party{}, err
	}
	unlistedInt := 0
	if unlisted {
		unlistedInt = 1
	}
	now := time.Now().UTC().Format(time.RFC3339)

	res, err := s.db.Exec(
		`INSERT INTO parties (slug, title, subtitle, notice, guests_json, cats_json, unlisted, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		slug, title, subtitle, notice, string(guestsJSON), string(catsJSON), unlistedInt, now,
	)
	if err != nil {
		return Party{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Party{}, err
	}
	return Party{
		ID:         id,
		Slug:       slug,
		Title:      title,
		Subtitle:   subtitle,
		Notice:     notice,
		Guests:     guests,
		Categories: categories,
		Unlisted:   unlisted,
		CreatedAt:  now,
	}, nil
}

type SeedBasic struct {
	Category string `json:"category"`
	Name     string `json:"name"`
	Note     string `json:"note"`
	Needed   int    `json:"needed"`
}

type PartyPreset struct {
	ID         string      `json:"id"`
	Label      string      `json:"label"`
	Subtitle   string      `json:"subtitle"`
	Categories []string    `json:"categories"`
	Basics     []SeedBasic `json:"basics"`
}

type PreviousPartyTemplate struct {
	Slug       string      `json:"slug"`
	Title      string      `json:"title"`
	Subtitle   string      `json:"subtitle"`
	Notice     string      `json:"notice"`
	Guests     []string    `json:"guests"`
	Categories []string    `json:"categories"`
	Basics     []SeedBasic `json:"basics"`
}

func (s *Store) CreatePartyWithBasics(desiredSlug, title, subtitle, notice string, guests, categories []string, unlisted bool, basics []SeedBasic) (Party, error) {
	party, err := s.CreateParty(desiredSlug, title, subtitle, notice, guests, categories, unlisted)
	if err != nil {
		return Party{}, err
	}
	if len(basics) == 0 {
		return party, nil
	}

	tx, err := s.db.Begin()
	if err != nil {
		return party, err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	fallbackCat := "Basics"
	if len(party.Categories) > 0 {
		fallbackCat = party.Categories[0]
	}
	for _, b := range basics {
		name := strings.TrimSpace(b.Name)
		if name == "" {
			continue
		}
		cat := strings.TrimSpace(b.Category)
		if cat == "" {
			cat = fallbackCat
		}
		needed := b.Needed
		if needed < 1 {
			needed = 1
		}
		if needed > 99 {
			needed = 99
		}
		if _, err := tx.Exec(
			`INSERT INTO items (party_id, category, name, note, needed, is_basic, created_at) VALUES (?, ?, ?, ?, ?, 1, ?)`,
			party.ID, cat, name, strings.TrimSpace(b.Note), needed, now,
		); err != nil {
			return party, err
		}
	}
	if err := tx.Commit(); err != nil {
		return party, err
	}
	return party, nil
}

func (s *Store) ListPreviousPartyTemplates(limit int) ([]PreviousPartyTemplate, error) {
	if limit < 1 {
		limit = 10
	}
	rows, err := s.db.Query(`
		SELECT id, slug, title, subtitle, notice, guests_json, cats_json
		FROM parties
		ORDER BY id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rowEntry struct {
		id  int64
		tpl PreviousPartyTemplate
	}
	var entries []rowEntry
	byID := make(map[int64]int)
	for rows.Next() {
		var id int64
		var slug, title, subtitle, notice, guestsRaw, catsRaw string
		if err := rows.Scan(&id, &slug, &title, &subtitle, &notice, &guestsRaw, &catsRaw); err != nil {
			return nil, err
		}
		tpl := PreviousPartyTemplate{
			Slug:       slug,
			Title:      title,
			Subtitle:   subtitle,
			Notice:     notice,
			Guests:     []string{},
			Categories: []string{},
			Basics:     []SeedBasic{},
		}
		_ = json.Unmarshal([]byte(guestsRaw), &tpl.Guests)
		_ = json.Unmarshal([]byte(catsRaw), &tpl.Categories)
		byID[id] = len(entries)
		entries = append(entries, rowEntry{id: id, tpl: tpl})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	brows, err := s.db.Query(`
		SELECT party_id, category, name, note, needed
		FROM items
		WHERE is_basic = 1
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer brows.Close()

	for brows.Next() {
		var partyID int64
		var b SeedBasic
		if err := brows.Scan(&partyID, &b.Category, &b.Name, &b.Note, &b.Needed); err != nil {
			return nil, err
		}
		if idx, ok := byID[partyID]; ok {
			entries[idx].tpl.Basics = append(entries[idx].tpl.Basics, b)
		}
	}
	if err := brows.Err(); err != nil {
		return nil, err
	}

	out := make([]PreviousPartyTemplate, len(entries))
	for i, e := range entries {
		out[i] = e.tpl
	}
	return out, nil
}

func (s *Store) GetPartyBySlug(slug string) (Party, error) {
	if !validSlugRe.MatchString(slug) {
		return Party{}, sql.ErrNoRows
	}
	var p Party
	var guestsRaw, catsRaw string
	var unlistedInt int
	err := s.db.QueryRow(`
		SELECT id, slug, title, subtitle, notice, guests_json, cats_json, unlisted, created_at
		FROM parties WHERE slug = ?
	`, slug).Scan(&p.ID, &p.Slug, &p.Title, &p.Subtitle, &p.Notice, &guestsRaw, &catsRaw, &unlistedInt, &p.CreatedAt)
	if err != nil {
		return Party{}, err
	}
	p.Unlisted = unlistedInt != 0
	p.Guests = []string{}
	p.Categories = []string{}
	_ = json.Unmarshal([]byte(guestsRaw), &p.Guests)
	_ = json.Unmarshal([]byte(catsRaw), &p.Categories)
	if len(p.Categories) == 0 {
		p.Categories = []string{"Basics", "Essen", "Getränke", "Sonstiges"}
	}
	return p, nil
}

func (s *Store) UpdateParty(partyID int64, title, subtitle, notice string, guests, categories []string, unlisted bool) (Party, error) {
	if guests == nil {
		guests = []string{}
	}
	if len(categories) == 0 {
		categories = []string{"Basics", "Essen", "Getränke", "Sonstiges"}
	}
	guestsJSON, err := json.Marshal(guests)
	if err != nil {
		return Party{}, err
	}
	catsJSON, err := json.Marshal(categories)
	if err != nil {
		return Party{}, err
	}
	unlistedInt := 0
	if unlisted {
		unlistedInt = 1
	}
	res, err := s.db.Exec(
		`UPDATE parties SET title = ?, subtitle = ?, notice = ?, guests_json = ?, cats_json = ?, unlisted = ? WHERE id = ?`,
		title, subtitle, notice, string(guestsJSON), string(catsJSON), unlistedInt, partyID,
	)
	if err != nil {
		return Party{}, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return Party{}, sql.ErrNoRows
	}
	var slug, createdAt string
	_ = s.db.QueryRow(`SELECT slug, created_at FROM parties WHERE id = ?`, partyID).Scan(&slug, &createdAt)
	return Party{
		ID:         partyID,
		Slug:       slug,
		Title:      title,
		Subtitle:   subtitle,
		Notice:     notice,
		Guests:     guests,
		Categories: categories,
		Unlisted:   unlisted,
		CreatedAt:  createdAt,
	}, nil
}

func (s *Store) DeletePartyBySlug(slug string) error {
	if !validSlugRe.MatchString(slug) {
		return sql.ErrNoRows
	}
	res, err := s.db.Exec(`DELETE FROM parties WHERE slug = ?`, slug)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) ListPartySummaries(includeAll bool, extraSlugs []string) ([]PartySummary, error) {
	rows, err := s.db.Query(`
		SELECT id, slug, title, subtitle, guests_json, unlisted, created_at
		FROM parties
		ORDER BY id DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	allowedExtra := make(map[string]bool, len(extraSlugs))
	for _, sl := range extraSlugs {
		allowedExtra[sl] = true
	}

	type rawP struct {
		id  int64
		sum PartySummary
	}
	var raw []rawP
	byID := make(map[int64]int)

	for rows.Next() {
		var id int64
		var slug, title, subtitle, guestsRaw, createdAt string
		var unlistedInt int
		if err := rows.Scan(&id, &slug, &title, &subtitle, &guestsRaw, &unlistedInt, &createdAt); err != nil {
			return nil, err
		}
		unlisted := unlistedInt != 0
		if !includeAll && unlisted && !allowedExtra[slug] {
			continue
		}
		var guests []string
		_ = json.Unmarshal([]byte(guestsRaw), &guests)
		byID[id] = len(raw)
		raw = append(raw, rawP{
			id: id,
			sum: PartySummary{
				Slug:        slug,
				Title:       title,
				Subtitle:    subtitle,
				Unlisted:    unlisted,
				GuestsCount: len(guests),
				CreatedAt:   createdAt,
			},
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Aggregate item & claim counts across parties.
	itemRows, err := s.db.Query(`
		SELECT i.party_id, i.needed, i.is_basic,
		       COALESCE(SUM(c.qty), 0) AS claimed_qty,
		       COUNT(c.id) AS claim_rows
		FROM items i
		LEFT JOIN claims c ON c.item_id = i.id
		GROUP BY i.id
	`)
	if err != nil {
		return nil, err
	}
	defer itemRows.Close()

	for itemRows.Next() {
		var partyID int64
		var needed, isBasic, claimedQty, claimRows int
		if err := itemRows.Scan(&partyID, &needed, &isBasic, &claimedQty, &claimRows); err != nil {
			return nil, err
		}
		idx, ok := byID[partyID]
		if !ok {
			continue
		}
		raw[idx].sum.ClaimsCount += claimRows
		if isBasic != 0 {
			raw[idx].sum.TotalBasics++
			if claimedQty < needed {
				raw[idx].sum.OpenBasics++
			}
		}
	}
	if err := itemRows.Err(); err != nil {
		return nil, err
	}

	out := make([]PartySummary, len(raw))
	for i, r := range raw {
		out[i] = r.sum
	}
	return out, nil
}

// --- Items & Claims ---

func (s *Store) ListItemsForParty(partyID int64) ([]Item, error) {
	rows, err := s.db.Query(`
		SELECT id, party_id, category, name, note, needed, is_basic, created_at
		FROM items
		WHERE party_id = ?
		ORDER BY is_basic DESC, id ASC
	`, partyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Item, 0)
	byID := make(map[int64]int)
	for rows.Next() {
		var it Item
		var basic int
		if err := rows.Scan(&it.ID, &it.PartyID, &it.Category, &it.Name, &it.Note, &it.Needed, &basic, &it.CreatedAt); err != nil {
			return nil, err
		}
		it.IsBasic = basic != 0
		it.Claims = make([]Claim, 0)
		byID[it.ID] = len(items)
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	crows, err := s.db.Query(`
		SELECT c.id, c.item_id, c.person, c.qty, c.note, c.created_at
		FROM claims c
		JOIN items i ON i.id = c.item_id
		WHERE i.party_id = ?
		ORDER BY c.id ASC
	`, partyID)
	if err != nil {
		return nil, err
	}
	defer crows.Close()

	for crows.Next() {
		var c Claim
		if err := crows.Scan(&c.ID, &c.ItemID, &c.Person, &c.Qty, &c.Note, &c.CreatedAt); err != nil {
			return nil, err
		}
		if idx, ok := byID[c.ItemID]; ok {
			items[idx].Claims = append(items[idx].Claims, c)
		}
	}
	return items, crows.Err()
}

// GlobalStats returns aggregate counts across all parties for Prometheus metrics.
func (s *Store) GlobalStats() (parties, basics, openBasics, contribs, claims int, err error) {
	if err = s.db.QueryRow(`SELECT COUNT(*) FROM parties`).Scan(&parties); err != nil {
		return
	}
	rows, err := s.db.Query(`
		SELECT i.needed, i.is_basic, COALESCE(SUM(c.qty), 0), COUNT(c.id)
		FROM items i
		LEFT JOIN claims c ON c.item_id = i.id
		GROUP BY i.id
	`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var needed, isBasic, claimedQty, claimRows int
		if err = rows.Scan(&needed, &isBasic, &claimedQty, &claimRows); err != nil {
			return
		}
		claims += claimRows
		if isBasic != 0 {
			basics++
			if claimedQty < needed {
				openBasics++
			}
		} else {
			contribs++
		}
	}
	err = rows.Err()
	return
}

func (s *Store) CreateItem(partyID int64, category, name, note string, needed int, isBasic bool, person string, qty int) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339)
	basicInt := 0
	if isBasic {
		basicInt = 1
	}
	if needed < 1 {
		needed = 1
	}

	res, err := tx.Exec(
		`INSERT INTO items (party_id, category, name, note, needed, is_basic, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		partyID, category, name, note, needed, basicInt, now,
	)
	if err != nil {
		return 0, err
	}
	itemID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}

	if person != "" {
		if qty < 1 {
			qty = 1
		}
		if _, err := tx.Exec(
			`INSERT INTO claims (item_id, person, qty, note, created_at) VALUES (?, ?, ?, '', ?)`,
			itemID, person, qty, now,
		); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return itemID, nil
}

func (s *Store) UpdateItem(partyID, itemID int64, category, name, note string, needed int) error {
	if needed < 1 {
		needed = 1
	}
	res, err := s.db.Exec(
		`UPDATE items SET category = ?, name = ?, note = ?, needed = ? WHERE id = ? AND party_id = ?`,
		category, name, note, needed, itemID, partyID,
	)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) UpdateItemNote(partyID, itemID int64, note string) error {
	res, err := s.db.Exec(`UPDATE items SET note = ? WHERE id = ? AND party_id = ?`, note, itemID, partyID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) UpdateItemNeeded(partyID, itemID int64, needed int) error {
	if needed < 1 {
		needed = 1
	}
	res, err := s.db.Exec(`UPDATE items SET needed = ? WHERE id = ? AND party_id = ?`, needed, itemID, partyID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) DeleteItem(partyID, itemID int64) error {
	res, err := s.db.Exec(`DELETE FROM items WHERE id = ? AND party_id = ?`, itemID, partyID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *Store) AddOrIncrementClaim(partyID, itemID int64, person string, qty int, note string) error {
	if qty < 1 {
		qty = 1
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM items WHERE id = ? AND party_id = ?`, itemID, partyID).Scan(&exists); err != nil {
		return err
	}

	if note == "" {
		var claimID int64
		var currentQty int
		err := tx.QueryRow(
			`SELECT id, qty FROM claims WHERE item_id = ? AND lower(person) = lower(?) AND note = '' LIMIT 1`,
			itemID, person,
		).Scan(&claimID, &currentQty)
		if err == nil {
			newQty := currentQty + qty
			if newQty > 99 {
				newQty = 99
			}
			if _, err := tx.Exec(`UPDATE claims SET qty = ? WHERE id = ?`, newQty, claimID); err != nil {
				return err
			}
			return tx.Commit()
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}

	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.Exec(
		`INSERT INTO claims (item_id, person, qty, note, created_at) VALUES (?, ?, ?, ?, ?)`,
		itemID, person, qty, note, now,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteClaim(partyID, claimID int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var itemID int64
	if err := tx.QueryRow(`
		SELECT c.item_id
		FROM claims c
		JOIN items i ON i.id = c.item_id
		WHERE c.id = ? AND i.party_id = ?
	`, claimID, partyID).Scan(&itemID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM claims WHERE id = ?`, claimID); err != nil {
		return err
	}

	var isBasic int
	var remaining int
	if err := tx.QueryRow(`SELECT is_basic FROM items WHERE id = ?`, itemID).Scan(&isBasic); err == nil && isBasic == 0 {
		if err := tx.QueryRow(`SELECT COUNT(*) FROM claims WHERE item_id = ?`, itemID).Scan(&remaining); err == nil && remaining == 0 {
			_, _ = tx.Exec(`DELETE FROM items WHERE id = ?`, itemID)
		}
	}

	return tx.Commit()
}

var ErrInvalidReassignTarget = errors.New("cannot reassign claims to the removed person")

type ClaimReassignment struct {
	ClaimID int64  `json:"claim_id"`
	Target  string `json:"target"` // empty = unassign ("nicht zugeteilt")
}

type RemovePersonResult struct {
	Reassigned int `json:"reassigned"`
	Unassigned int `json:"unassigned"`
}

// RemovePersonFromParty atomically removes a person from a party's guest list
// and either reassigns each of their claims to another participant or unassigns
// them (converting unassigned items into open basic needs so they remain visible).
func (s *Store) RemovePersonFromParty(partyID int64, person, defaultTarget string, reassignments []ClaimReassignment) (RemovePersonResult, error) {
	person = strings.TrimSpace(person)
	defaultTarget = strings.TrimSpace(defaultTarget)
	if person == "" {
		return RemovePersonResult{}, errors.New("person is required")
	}
	if defaultTarget != "" && strings.EqualFold(defaultTarget, person) {
		return RemovePersonResult{}, ErrInvalidReassignTarget
	}

	reassignByID := make(map[int64]string, len(reassignments))
	for _, r := range reassignments {
		t := strings.TrimSpace(r.Target)
		if t != "" && strings.EqualFold(t, person) {
			return RemovePersonResult{}, ErrInvalidReassignTarget
		}
		reassignByID[r.ClaimID] = t
	}

	tx, err := s.db.Begin()
	if err != nil {
		return RemovePersonResult{}, err
	}
	defer tx.Rollback()

	var guestsJSON string
	if err := tx.QueryRow(`SELECT guests_json FROM parties WHERE id = ?`, partyID).Scan(&guestsJSON); err != nil {
		return RemovePersonResult{}, err
	}
	var currentGuests []string
	_ = json.Unmarshal([]byte(guestsJSON), &currentGuests)

	remainingGuests := make([]string, 0, len(currentGuests))
	canonicalGuest := make(map[string]string, len(currentGuests))
	for _, g := range currentGuests {
		if strings.EqualFold(strings.TrimSpace(g), person) {
			continue
		}
		remainingGuests = append(remainingGuests, g)
		canonicalGuest[strings.ToLower(strings.TrimSpace(g))] = g
	}

	type personClaim struct {
		id     int64
		itemID int64
		qty    int
		note   string
	}
	rows, err := tx.Query(`
		SELECT c.id, c.item_id, c.qty, c.note
		FROM claims c
		JOIN items i ON i.id = c.item_id
		WHERE i.party_id = ? AND lower(trim(c.person)) = lower(?)
		ORDER BY c.id ASC
	`, partyID, person)
	if err != nil {
		return RemovePersonResult{}, err
	}
	var pClaims []personClaim
	for rows.Next() {
		var pc personClaim
		if err := rows.Scan(&pc.id, &pc.itemID, &pc.qty, &pc.note); err != nil {
			rows.Close()
			return RemovePersonResult{}, err
		}
		pClaims = append(pClaims, pc)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return RemovePersonResult{}, err
	}
	rows.Close()

	var res RemovePersonResult
	unassignedQtyByItem := make(map[int64]int)

	for _, pc := range pClaims {
		target, ok := reassignByID[pc.id]
		if !ok {
			target = defaultTarget
		}
		if target == "" {
			if _, err := tx.Exec(`DELETE FROM claims WHERE id = ?`, pc.id); err != nil {
				return RemovePersonResult{}, err
			}
			unassignedQtyByItem[pc.itemID] += pc.qty
			res.Unassigned++
			continue
		}

		if canon, ok := canonicalGuest[strings.ToLower(target)]; ok {
			target = canon
		}

		merged := false
		if strings.TrimSpace(pc.note) == "" {
			var existingID int64
			var existingQty int
			err := tx.QueryRow(`
				SELECT id, qty FROM claims
				WHERE item_id = ? AND lower(trim(person)) = lower(?) AND note = '' AND id != ?
				LIMIT 1
			`, pc.itemID, target, pc.id).Scan(&existingID, &existingQty)
			if err == nil {
				newQty := existingQty + pc.qty
				if newQty > 99 {
					newQty = 99
				}
				if _, err := tx.Exec(`UPDATE claims SET qty = ? WHERE id = ?`, newQty, existingID); err != nil {
					return RemovePersonResult{}, err
				}
				if _, err := tx.Exec(`DELETE FROM claims WHERE id = ?`, pc.id); err != nil {
					return RemovePersonResult{}, err
				}
				merged = true
			} else if !errors.Is(err, sql.ErrNoRows) {
				return RemovePersonResult{}, err
			}
		}
		if !merged {
			if _, err := tx.Exec(`UPDATE claims SET person = ? WHERE id = ?`, target, pc.id); err != nil {
				return RemovePersonResult{}, err
			}
		}
		res.Reassigned++
	}

	for itemID, removedQty := range unassignedQtyByItem {
		var needed int
		if err := tx.QueryRow(`SELECT needed FROM items WHERE id = ?`, itemID).Scan(&needed); err != nil {
			return RemovePersonResult{}, err
		}
		var rem int
		if err := tx.QueryRow(`SELECT COALESCE(SUM(qty), 0) FROM claims WHERE item_id = ?`, itemID).Scan(&rem); err != nil {
			return RemovePersonResult{}, err
		}
		newNeeded := needed
		if rem+removedQty > newNeeded {
			newNeeded = rem + removedQty
		}
		if newNeeded < 1 {
			newNeeded = 1
		}
		if newNeeded > 99 {
			newNeeded = 99
		}
		if _, err := tx.Exec(`UPDATE items SET is_basic = 1, needed = ? WHERE id = ?`, newNeeded, itemID); err != nil {
			return RemovePersonResult{}, err
		}
	}

	nextGuestsJSON, err := json.Marshal(remainingGuests)
	if err != nil {
		return RemovePersonResult{}, err
	}
	if _, err := tx.Exec(`UPDATE parties SET guests_json = ? WHERE id = ?`, string(nextGuestsJSON), partyID); err != nil {
		return RemovePersonResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return RemovePersonResult{}, err
	}
	return res, nil
}
