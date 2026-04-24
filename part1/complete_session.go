package part1

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

var db *sql.DB

func CompleteSession(w http.ResponseWriter, r *http.Request) {
	// Add context with timeout to prevent long-running requests
	// This prevents resource exhaustion and ensures timely responses
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var payload struct {
		UserID  string `json:"user_id"`
		Answers []struct {
			QuestionID    string  `json:"question_id"`
			Subject       string  `json:"subject"`
			Subtopic      string  `json:"subtopic"`
			TrapType      *string `json:"trap_type"` // null if no trap
			IsCorrect     bool    `json:"is_correct"`
			StudentAnswer string  `json:"student_answer"`
			Marks         int     `json:"marks"`
			Difficulty    string  `json:"difficulty"`
			PaperType     string  `json:"paper_type"`
			TimeSpentSecs int     `json:"time_spent_seconds"`
		} `json:"answers"`
	}

	// Adds subtopicAggregate to calculate performance per subtopic in one pass
	var subtopicAggregate = make(map[string]struct {
		TotalAttempts     int
		WrongAttempts     int
		TrapWrongAttempts int
	})

	// Handle JSON decoding errors gracefully
	// This ensures that clients receive meaningful error messages and prevents server crashes due to malformed input
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	sessionID := uuid.New().String()

	// Validate input data to ensure required fields are present and correctly formatted
	// This prevents processing of invalid data and provides clear feedback to clients about what is wrong with their request
	if payload.UserID == "" {
		http.Error(w, "user_id is required", http.StatusBadRequest)
		return
	}
	if len(payload.Answers) == 0 {
		http.Error(w, "no answers provided", http.StatusBadRequest)
		return
	}

	// Implement Transaction to ensure data integrity
	// This ensures that all database operations either succeed or fail together, preventing partial data states
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		http.Error(w, "failed to start transaction", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	// Insert session record
	// Assume 1 session exams using paper type of the first question for simplicity
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO sessions (id, user_id, session_type, status, paper_type, started_at, ended_at, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW(), NOW(), NOW())
	`, sessionID, payload.UserID, "practice", "completed", payload.Answers[0].PaperType); err != nil {
		http.Error(w, "failed to insert session", http.StatusInternalServerError)
		return
	}

	// Implement Bulk Insert for better performance
	// This reduces the number of database round-trips, improving performance when inserting multiple records
	queryAttempts := `
        INSERT INTO attempts (
            user_id, question_id, session_id, subtopic, trap_type, subject,
            is_correct, student_answer, marks, difficulty, paper_type,
            time_spent_seconds, time_started_at, time_ended_at
        ) VALUES `
	argsAttempts := []interface{}
	valuesAttempts := []string{}
	for i, answer := range payload.Answers {
		// Building the bulk insert query with parameter placeholders
		valuesAttempts = append(valuesAttempts, fmt.Sprintf("($%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, NOW(), NOW())",
			i*12+1, i*12+2, i*12+3, i*12+4, i*12+5, i*12+6, i*12+7, i*12+8, i*12+9, i*12+10, i*12+11, i*12+12))
		argsAttempts = append(argsAttempts, payload.UserID, answer.QuestionID, sessionID, answer.Subtopic,
			answer.TrapType, answer.Subject, answer.IsCorrect, answer.StudentAnswer,
			answer.Marks, answer.Difficulty, answer.PaperType, answer.TimeSpentSecs)

		// Building subtopic aggregate for performance calculation
		agg := subtopicAggregate[answer.Subtopic]
		agg.TotalAttempts++
		if !answer.IsCorrect {
			agg.WrongAttempts++
			if answer.TrapType != nil {
				agg.TrapWrongAttempts++
			}
		}
		subtopicAggregate[answer.Subtopic] = agg
	}
	queryAttempts += strings.Join(valuesAttempts, ",")
	// Handle database errors properly
	// This ensures that clients receive meaningful error messages and allows for easier debugging of database issues
	if _, err := tx.ExecContext(ctx, queryAttempts, argsAttempts...); err != nil {
		http.Error(w, "failed to insert attempts", http.StatusInternalServerError)
		return
	}

	// Upsert user subtopic performance
	// This allows us to maintain a running total of the user's performance per subtopic, which can be used for personalized feedback and recommendations
	for subtopic, agg := range subtopicAggregate {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_subtopic_performance (
				user_id, subtopic, total_attempts, wrong_attempts, trap_wrong_attempts, last_attempted_at
			)
			VALUES ($1, $2, $3, $4, $5, NOW())
			ON CONFLICT (user_id, subtopic) DO UPDATE SET
				total_attempts = user_subtopic_performance.total_attempts + $3,
				wrong_attempts = user_subtopic_performance.wrong_attempts + $4,
				trap_wrong_attempts = user_subtopic_performance.trap_wrong_attempts + $5,
				last_attempted_at = NOW()
		`, payload.UserID, subtopic, agg.TotalAttempts, agg.WrongAttempts, agg.TrapWrongAttempts); err != nil {
			http.Error(w, "failed to upsert performance", http.StatusInternalServerError)
			return
		}
	}

	// Commit transaction after all operations are successful
	// This ensures that all changes are saved to the database and that the system remains in a consistent state
	if err := tx.Commit(); err != nil {
		http.Error(w, "failed to commit", http.StatusInternalServerError)
		return
	}

	// Scan weakness on user_subtopic_performance to identify weak areas
	rows, err := db.QueryContext(ctx, `
		SELECT subtopic,
			   total_attempts as total,
			   wrong_attempts as wrong
		FROM user_subtopic_performance
		WHERE user_id = $1
	`, payload.UserID)
	// Handle query errors properly
	// This ensures that clients receive meaningful error messages and allows for easier debugging of database issues
	if err != nil {
		http.Error(w, "failed to query performance", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	type WeaknessSummary struct {
		Subtopic  string  `json:"subtopic"`
		ErrorRate float64 `json:"error_rate"`
	}

	var weaknesses []WeaknessSummary
	for rows.Next() {
		var ws WeaknessSummary
		var total, wrong int
		// Handle scanning errors properly
		// This ensures that clients receive meaningful error messages and allows for easier debugging of data processing issues
		if err := rows.Scan(&ws.Subtopic, &total, &wrong); err != nil {
			http.Error(w, "failed to scan performance data", http.StatusInternalServerError)
			return
		}

		if total == 0 {
			continue // Avoid division by zero
		}
		ws.ErrorRate = float64(wrong) / float64(total) * 100
		if ws.ErrorRate > 40 {
			weaknesses = append(weaknesses, ws)
		}
	}

	if err := json.NewEncoder(w).Encode(weaknesses); err != nil {
		http.Error(w, "failed to encode weaknesses", http.StatusInternalServerError)
		return
	}
}
