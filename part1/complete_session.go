func CompleteSession(w http.ResponseWriter, r *http.Request) {
	// Add context with timeout to prevent long-running requests
	// This prevents resource exhaustion and ensures timely responses
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	var payload struct {
		UserID  string `json:"user_id"`
		Answers []struct {
			QuestionID    string  `json:"question_id"`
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

	// 3. Implement Transaction to ensure data integrity
	// This ensures that all database operations either succeed or fail together, preventing partial data states
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		http.Error(w, "failed to start transaction", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	// Insert session record
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO sessions (id, user_id, session_type, status, paper_type, started_at, ended_at, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW(), NOW(), NOW())
	`, sessionID, payload.UserID, "practice", "completed", "main"); err != nil {
		http.Error(w, "failed to insert session", http.StatusInternalServerError)
		return
	}

	// Implement Bulk Insert for better performance
	// This reduces the number of database round-trips, improving performance when inserting multiple records
	queryAttempts := `
        INSERT INTO attempts (
            user_id, question_id, session_id, subtopic, trap_type,
            is_correct, student_answer, marks, difficulty, paper_type,
            time_spent_seconds, time_started_at, time_ended_at
        ) VALUES `
	argsAttempts := []interface{}
	valuesAttempts := []string{}
	for i, answer := range payload.Answers {
		// Building the bulk insert query with parameter placeholders
		valuesAttempts = append(valuesAttempts, fmt.Sprintf("($%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, $%d, NOW(), NOW())",
			i*11+1, i*11+2, i*11+3, i*11+4, i*11+5, i*11+6, i*11+7, i*11+8, i*11+9, i*11+10, i*11+11))
		argsAttempts = append(argsAttempts, payload.UserID, answer.QuestionID, sessionID, answer.Subtopic,
			answer.TrapType, answer.IsCorrect, answer.StudentAnswer,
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
			   total_attempts,
			   wrong_attempts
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
		var w WeaknessSummary
		var total, wrong int
		// Handle scanning errors properly
		// This ensures that clients receive meaningful error messages and allows for easier debugging of data processing issues
		if err := rows.Scan(&w.Subtopic, &total, &wrong); err != nil {
			http.Error(w, "failed to scan performance data", http.StatusInternalServerError)
			return
		}
		w.ErrorRate = float64(wrong) / float64(total) * 100
		if w.ErrorRate > 40 {
			weaknesses = append(weaknesses, w)
		}
	}

	json.NewEncoder(w).Encode(weaknesses)
}