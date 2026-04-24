package part3

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const latestAttemptLimit = 15

// UpdateReadinessScore safely recalculates readiness from the latest attempts.
// It uses a transaction and row-level lock on user_readiness to avoid concurrent overwrites.
func UpdateReadinessScore(ctx context.Context, userID string, db *sql.DB) error {
	if userID == "" {
		return errors.New("userID is required")
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Ensure the readiness row exists before locking it.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO user_readiness (user_id, score, grade, calculated_at)
		VALUES ($1, 0, 'D', NOW())
		ON CONFLICT (user_id) DO NOTHING
	`, userID); err != nil {
		return fmt.Errorf("failed to ensure readiness row: %w", err)
	}

	// Lock the row so concurrent updates for the same user serialize cleanly.
	if _, err := tx.ExecContext(ctx, `
		SELECT 1
		FROM user_readiness
		WHERE user_id = $1
		FOR UPDATE
	`, userID); err != nil {
		return fmt.Errorf("failed to lock readiness row: %w", err)
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT is_correct, trap_type
		FROM attempts
		WHERE user_id = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2
	`, userID, latestAttemptLimit)
	if err != nil {
		return fmt.Errorf("failed to load latest attempts: %w", err)
	}
	defer rows.Close()

	var total int
	var points float64
	for rows.Next() {
		var isCorrect bool
		var trapType *string
		if err := rows.Scan(&isCorrect, &trapType); err != nil {
			return fmt.Errorf("failed to scan attempt row: %w", err)
		}

		total++
		if isCorrect {
			points++
			continue
		}

		if trapType != nil {
			points -= 0.5
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("failed to read attempt rows: %w", err)
	}

	if total == 0 {
		return tx.Commit()
	}

	score := (points / float64(total)) * 100
	if score < 0 {
		score = 0
	}

	grade := scoreToGrade(score)

	if _, err := tx.ExecContext(ctx, `
		UPDATE user_readiness
		SET score = $1,
			grade = $2,
			calculated_at = NOW()
		WHERE user_id = $3
	`, score, grade, userID); err != nil {
		return fmt.Errorf("failed to update readiness: %w", err)
	}

	return tx.Commit()
}

func scoreToGrade(score float64) string {
	switch {
	case score >= 85:
		return "A+"
	case score >= 70:
		return "A"
	case score >= 55:
		return "B"
	case score >= 40:
		return "C"
	default:
		return "D"
	}
}
