package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"noone/internal/comm/traffic"
	"noone/internal/sqlitedb"
)

func trafficProfileJSON(profile *traffic.TrafficProfile) string {
	if profile == nil {
		return ""
	}
	raw, err := json.Marshal(profile)
	if err != nil {
		return ""
	}
	return string(raw)
}

func (s *Store) querySingleDistinctSitePSKForProfile(profileID string) string {
	rows, err := s.db.Query(
		`SELECT DISTINCT LOWER(TRIM(psk_hex)) FROM sites WHERE traffic_profile_id = ? AND LENGTH(TRIM(psk_hex)) = 64`,
		profileID,
	)
	if err != nil {
		return ""
	}
	defer rows.Close()

	var candidates []string
	for rows.Next() {
		var psk string
		if err := rows.Scan(&psk); err != nil {
			return ""
		}
		if _, _, derErr := traffic.DerivePSKFromPassword(psk); derErr == nil {
			candidates = append(candidates, psk)
		}
	}
	if rows.Err() != nil || len(candidates) != 1 {
		return ""
	}
	return candidates[0]
}

func (s *Store) backfillTrafficProfileCredentials() error {
	type pendingRow struct {
		id       string
		builtin  int
		password string
		pskHex   string
		specJSON string
	}
	pending, err := func() ([]pendingRow, error) {
		rows, qerr := s.db.Query(
			`SELECT id, builtin, password, psk_hex, spec_json FROM traffic_profiles WHERE TRIM(psk_hex) = '' OR TRIM(password) = ''`,
		)
		if qerr != nil {
			return nil, fmt.Errorf("query traffic profiles missing credentials: %w", qerr)
		}
		defer rows.Close()

		var out []pendingRow
		for rows.Next() {
			var r pendingRow
			if scanErr := rows.Scan(&r.id, &r.builtin, &r.password, &r.pskHex, &r.specJSON); scanErr != nil {
				return nil, scanErr
			}
			out = append(out, r)
		}
		if rerr := rows.Err(); rerr != nil {
			return nil, rerr
		}
		return out, nil
	}()
	if err != nil {
		return err
	}
	for _, r := range pending {
		var spec traffic.TrafficProfile
		parsed := json.Unmarshal([]byte(r.specJSON), &spec) == nil && strings.TrimSpace(r.specJSON) != ""
		if strings.TrimSpace(r.password) != "" {
			spec.Password = strings.TrimSpace(r.password)
		}
		if strings.TrimSpace(r.pskHex) != "" {
			spec.PSKHex = strings.TrimSpace(r.pskHex)
		}
		if r.builtin == 0 && strings.TrimSpace(spec.Password) == "" && strings.TrimSpace(spec.PSKHex) == "" {
			if legacySitePSK := s.querySingleDistinctSitePSKForProfile(r.id); legacySitePSK != "" {
				spec.Password = legacySitePSK
				spec.PSKHex = legacySitePSK
			}
		}
		var pw, pskHex string
		if withCreds, credErr := spec.WithCredentials(""); credErr == nil {
			pw = withCreds.Password
			pskHex = withCreds.PSKHex
			spec.Password = pw
			spec.PSKHex = pskHex
		} else {
			genPW, genErr := traffic.GenerateProfilePassword()
			if genErr != nil {
				return genErr
			}
			_, genHex, derErr := traffic.DerivePSKFromPassword(genPW)
			if derErr != nil {
				return derErr
			}
			pw = genPW
			pskHex = genHex
			spec.Password = pw
			spec.PSKHex = pskHex
		}
		nextSpec := r.specJSON
		if parsed {
			if rawMap := map[string]any{}; json.Unmarshal([]byte(r.specJSON), &rawMap) == nil && len(rawMap) > 0 {
				rawMap["password"] = pw
				rawMap["psk_hex"] = pskHex
				if updated, merr := json.Marshal(rawMap); merr == nil {
					nextSpec = string(updated)
				}
			}
		}
		if _, err := s.db.Exec(
			`UPDATE traffic_profiles SET password = ?, psk_hex = ?, spec_json = ? WHERE id = ?`,
			pw, pskHex, nextSpec, r.id,
		); err != nil {
			return fmt.Errorf("backfill credentials for traffic profile %s: %w", r.id, err)
		}
	}
	return nil
}

func (s *Store) ListTrafficProfiles(ctx context.Context) ([]TrafficProfileRecord, error) {
	rows, err := s.reader().QueryContext(ctx, `SELECT id, name, description, builtin, password, psk_hex, spec_json, contract_hash, created_at, updated_at FROM traffic_profiles ORDER BY builtin DESC, LOWER(name), id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	profiles := []TrafficProfileRecord{}
	for rows.Next() {
		var profile TrafficProfileRecord
		var builtin int
		if err := rows.Scan(&profile.ID, &profile.Name, &profile.Description, &builtin, &profile.Password, &profile.PSKHex, &profile.SpecJSON, &profile.ContractHash, &profile.CreatedAt, &profile.UpdatedAt); err != nil {
			return nil, err
		}
		profile.Builtin = builtin != 0
		profiles = append(profiles, profile)
	}
	return profiles, rows.Err()
}

func (s *Store) GetTrafficProfile(ctx context.Context, id string) (*TrafficProfileRecord, error) {
	var profile TrafficProfileRecord
	var builtin int
	err := s.reader().QueryRowContext(ctx, `SELECT id, name, description, builtin, password, psk_hex, spec_json, contract_hash, created_at, updated_at FROM traffic_profiles WHERE id = ?`, id).Scan(&profile.ID, &profile.Name, &profile.Description, &builtin, &profile.Password, &profile.PSKHex, &profile.SpecJSON, &profile.ContractHash, &profile.CreatedAt, &profile.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	profile.Builtin = builtin != 0
	return &profile, nil
}

func (s *Store) CreateTrafficProfile(ctx context.Context, profile TrafficProfileRecord) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO traffic_profiles (id, name, description, builtin, password, psk_hex, spec_json, contract_hash, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, profile.ID, profile.Name, profile.Description, boolToInt(profile.Builtin), profile.Password, strings.ToLower(strings.TrimSpace(profile.PSKHex)), profile.SpecJSON, profile.ContractHash, profile.CreatedAt, profile.UpdatedAt)
	if err != nil && sqlitedb.IsUniqueConstraint(err) {
		return fmt.Errorf("%w: %w", ErrConflict, err)
	}
	return err
}

func (s *Store) UpsertBuiltinTrafficProfile(ctx context.Context, profile TrafficProfileRecord) error {
	var existingPassword, existingPSK string
	err := s.db.QueryRowContext(ctx, `SELECT password, psk_hex FROM traffic_profiles WHERE id = ? AND builtin = 1`, profile.ID).Scan(&existingPassword, &existingPSK)
	if err == nil {
		pw := profile.Password
		pskHex := strings.ToLower(strings.TrimSpace(profile.PSKHex))
		specJSON := profile.SpecJSON
		if strings.TrimSpace(existingPSK) != "" {
			pw = existingPassword
			pskHex = strings.ToLower(strings.TrimSpace(existingPSK))
			var parsed traffic.TrafficProfile
			if json.Unmarshal([]byte(specJSON), &parsed) == nil {
				parsed.Password = pw
				parsed.PSKHex = pskHex
				if raw, merr := json.Marshal(parsed); merr == nil {
					specJSON = string(raw)
				}
			}
		}
		_, updErr := s.db.ExecContext(ctx,
			`UPDATE traffic_profiles SET name = ?, description = ?, password = ?, psk_hex = ?, spec_json = ?, contract_hash = ?, updated_at = ? WHERE id = ? AND builtin = 1`,
			profile.Name, profile.Description, pw, pskHex, specJSON, profile.ContractHash, profile.UpdatedAt, profile.ID)
		return updErr
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO traffic_profiles (id, name, description, builtin, password, psk_hex, spec_json, contract_hash, created_at, updated_at) VALUES (?, ?, ?, 1, ?, ?, ?, ?, ?, ?)`,
		profile.ID, profile.Name, profile.Description, profile.Password, strings.ToLower(strings.TrimSpace(profile.PSKHex)), profile.SpecJSON, profile.ContractHash, profile.CreatedAt, profile.UpdatedAt)
	return err
}

func (s *Store) CountSitesByTrafficProfile(ctx context.Context, profileID string) (int, error) {
	var count int
	err := s.reader().QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE traffic_profile_id = ?`, profileID).Scan(&count)
	return count, err
}

func (s *Store) UpdateTrafficProfile(ctx context.Context, profile TrafficProfileRecord) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var builtin int
	if err := tx.QueryRowContext(ctx, `SELECT builtin FROM traffic_profiles WHERE id = ?`, profile.ID).Scan(&builtin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if builtin != 0 {
		return ErrNotFound
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE traffic_profile_id = ?`, profile.ID).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: %s is referenced by %d site(s)", ErrTrafficProfileInUse, profile.ID, count)
	}
	res, err := tx.ExecContext(ctx, `UPDATE traffic_profiles SET name = ?, description = ?, password = ?, psk_hex = ?, spec_json = ?, contract_hash = ?, updated_at = ? WHERE id = ? AND builtin = 0`, profile.Name, profile.Description, profile.Password, strings.ToLower(strings.TrimSpace(profile.PSKHex)), profile.SpecJSON, profile.ContractHash, profile.UpdatedAt, profile.ID)
	if err != nil {
		if sqlitedb.IsUniqueConstraint(err) {
			return fmt.Errorf("%w: %w", ErrConflict, err)
		}
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) UpdateTrafficProfileCredentials(ctx context.Context, id, password, pskHex, specJSON, updatedAt string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM traffic_profiles WHERE id = ?`, id).Scan(&exists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE traffic_profile_id = ?`, id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: %s is referenced by %d site(s)", ErrTrafficProfileInUse, id, count)
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE traffic_profiles SET password = ?, psk_hex = ?, spec_json = ?, updated_at = ? WHERE id = ?`,
		password, strings.ToLower(strings.TrimSpace(pskHex)), specJSON, updatedAt, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) SyncSitesForTrafficProfile(ctx context.Context, profileID, prevPSKHex, pskHex, profileJSON, contractHash string, forcePSK bool) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	type boundSiteRow struct {
		id     string
		pskHex string
	}
	boundSites, err := func() ([]boundSiteRow, error) {
		rows, qerr := tx.QueryContext(ctx, `SELECT id, psk_hex FROM sites WHERE traffic_profile_id = ?`, profileID)
		if qerr != nil {
			return nil, qerr
		}
		defer rows.Close()

		var out []boundSiteRow
		for rows.Next() {
			var r boundSiteRow
			if scanErr := rows.Scan(&r.id, &r.pskHex); scanErr != nil {
				return nil, scanErr
			}
			out = append(out, r)
		}
		if rerr := rows.Err(); rerr != nil {
			return nil, rerr
		}
		return out, nil
	}()
	if err != nil {
		return nil, err
	}

	normPrev := strings.ToLower(strings.TrimSpace(prevPSKHex))
	normNext := strings.ToLower(strings.TrimSpace(pskHex))
	siteIDs := make([]string, 0, len(boundSites))
	for _, st := range boundSites {
		siteIDs = append(siteIDs, st.id)
		curPSK := strings.ToLower(strings.TrimSpace(st.pskHex))
		if forcePSK || curPSK == "" || (normPrev != "" && curPSK == normPrev) {
			if _, err := tx.ExecContext(ctx,
				`UPDATE sites SET psk_hex = ?, traffic_profile_json = ?, traffic_profile_hash = ? WHERE id = ?`,
				normNext, profileJSON, contractHash, st.id,
			); err != nil {
				return nil, err
			}
			continue
		}
		// Preserve site-specific / legacy pre-migration PSK when syncing non-password contract edits.
		siteProfileJSON := profileJSON
		var parsed traffic.TrafficProfile
		if json.Unmarshal([]byte(profileJSON), &parsed) == nil {
			parsed.Password = curPSK
			parsed.PSKHex = curPSK
			if raw, merr := json.Marshal(parsed); merr == nil {
				siteProfileJSON = string(raw)
			}
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE sites SET traffic_profile_json = ?, traffic_profile_hash = ? WHERE id = ?`,
			siteProfileJSON, contractHash, st.id,
		); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return siteIDs, nil
}

func (s *Store) DeleteTrafficProfile(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var builtin int
	if err := tx.QueryRowContext(ctx, `SELECT builtin FROM traffic_profiles WHERE id = ?`, id).Scan(&builtin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if builtin != 0 {
		return ErrNotFound
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sites WHERE traffic_profile_id = ?`, id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: %s is referenced by %d site(s)", ErrTrafficProfileInUse, id, count)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM traffic_profiles WHERE id = ? AND builtin = 0`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

func (s *Store) UpdateSitePendingTrafficHash(ctx context.Context, siteID, hash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sites SET pending_hash = ? WHERE id = ?`, hash, siteID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ConfirmSiteDeployment(ctx context.Context, siteID, hash string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE sites SET deployed_traffic_hash = ?, pending_hash = '' WHERE id = ? AND (pending_hash = ? OR traffic_profile_hash = ?)`, hash, siteID, hash, hash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM sites WHERE id = ?`, siteID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return ErrConflict
	}
	return nil
}

// ConfirmSiteHandshakeDeployment records the verified active contract hash after a live NNEP handshake
// and clears pending_hash only when it matches the confirmed contract.
func (s *Store) ConfirmSiteHandshakeDeployment(ctx context.Context, siteID, hash string) error {
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE sites
		 SET deployed_traffic_hash = ?,
		     pending_hash = CASE WHEN pending_hash = ? THEN '' ELSE pending_hash END
		 WHERE id = ? AND (traffic_profile_hash = ? OR traffic_profile_hash = '')`,
		hash, hash, siteID, hash,
	)
	return err
}

// ==================== Collection Runs & Snapshots ====================
