package part2

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	defaultTimeout       = 6 * time.Second
	defaultCacheTTL      = 24 * time.Hour
	defaultStaleCacheTTL = 7 * 24 * time.Hour
	maxLLMRetry          = 2
)

var ErrLLMUnavailable = errors.New("llm provider unavailable")

type Cache interface {
	Get(ctx context.Context, key string) (string, error)
	Set(ctx context.Context, key, value string, ttl time.Duration) error
}

type LLMClient interface {
	Generate(ctx context.Context, prompt string) (string, error)
}

// GenerateExplanation uses cache-first reads to reduce latency and cost.
// If the provider is unavailable, it falls back to stale cache or a safe default explanation.
func GenerateExplanation(ctx context.Context, question, wrongAnswer, correctAnswer, subtopic string, cache Cache, llmClient LLMClient) (string, error) {
	// Validate inputs to avoid unnecessary processing and provide early feedback on missing data, which can help with debugging and ensure that the function is used correctly.
	if strings.TrimSpace(question) == "" || strings.TrimSpace(correctAnswer) == "" {
		return "", errors.New("question and correctAnswer are required")
	}

	// Use a context with timeout to ensure that we don't wait indefinitely for the LLM provider, which can help maintain responsiveness and prevent resource exhaustion in case of provider issues.
	ctx, cancel := context.WithTimeout(ctx, defaultTimeout)
	defer cancel()

	// Generate a cache key based on the question, wrong answer, correct answer, and subtopic to enable caching of explanations. This can significantly reduce latency and cost for repeated requests with the same inputs.
	cacheKey := explanationCacheKey(question, subtopic, wrongAnswer, correctAnswer)
	// Also generate a separate cache key for stale explanations, which can be used as a fallback when the LLM provider is unavailable. This allows us to provide a better user experience by still offering an explanation even when we can't generate a new one.
	staleCacheKey := cacheKey + ":stale"

	// Try to get a fresh explanation from cache first to minimize latency and cost. This is the most efficient path for repeated requests with the same inputs.
	if cached, err := cache.Get(ctx, cacheKey); err == nil && strings.TrimSpace(cached) != "" {
		return cached, nil
	}

	prompt := buildPrompt(question, wrongAnswer, correctAnswer, subtopic)

	var explanation string
	var lastErr error
	// Implement a retry mechanism for the LLM provider to handle transient issues, which can improve reliability. We use an exponential backoff strategy to avoid overwhelming the provider while still giving it a chance to recover.
	for attempt := 0; attempt <= maxLLMRetry; attempt++ {
		explanation, lastErr = llmClient.Generate(ctx, prompt)
		if lastErr == nil && strings.TrimSpace(explanation) != "" {
			break
		}

		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}

		if attempt < maxLLMRetry {
			time.Sleep(time.Duration(150*(attempt+1)) * time.Millisecond)
		}
	}

	// If we couldn't get a fresh explanation, try to return a stale one from cache before falling back to a default explanation. This allows us to provide some value to the user even when we can't generate a new explanation, improving the overall user experience.
	if strings.TrimSpace(explanation) == "" || lastErr != nil {
		if stale, err := cache.Get(ctx, staleCacheKey); err == nil && strings.TrimSpace(stale) != "" {
			return stale, nil
		}

		return fallbackExplanation(question, wrongAnswer, correctAnswer, subtopic), ErrLLMUnavailable
	}

	// Cache the new explanation for future requests. This helps improve performance and reduce costs for repeated requests with the same inputs.
	_ = cache.Set(ctx, cacheKey, explanation, defaultCacheTTL)
	_ = cache.Set(ctx, staleCacheKey, explanation, defaultStaleCacheTTL)

	return explanation, nil
}

func explanationCacheKey(question, subtopic, wrongAnswer, correctAnswer string) string {
	wrongAnswerHash := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(wrongAnswer))))
	correctAnswerHash := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(correctAnswer))))
	return fmt.Sprintf(
		"explanation:%s:%s:%s:%s",
		strings.ToLower(strings.TrimSpace(subtopic)),
		strings.ToLower(strings.TrimSpace(question)),
		hex.EncodeToString(wrongAnswerHash[:]),
		hex.EncodeToString(correctAnswerHash[:]),
	)
}

func buildPrompt(question, wrongAnswer, correctAnswer, subtopic string) string {
	return fmt.Sprintf(
		`You are Fokuslah Tutor, an SPM tutor for Malaysian students aged 16-17.

	Goal:
	- Help the student understand their mistake quickly.
	- Use simple secondary-school level English.

	Style rules:
	- Friendly, encouraging, never judgmental.
	- Keep total length between 120 and 220 words.
	- Avoid university-level terms unless necessary.
	- If a technical term is needed, explain it in one short sentence.

	Output format (use these exact section titles):
	1) Why Your Answer Is Incorrect
	2) What Likely Went Wrong
	3) Step-by-Step Correct Method
	4) Quick Check Tip
	5) Try One Similar Mini-Practice

	Question: %s
	Student wrong answer: %s
	Correct answer: %s
	Subtopic: %s

	Important:
	- In section 3, show numbered steps.
	- In section 5, create one short similar problem WITHOUT giving the solution.
	- Do not mention being an AI model.
	`,
		strings.TrimSpace(question),
		strings.TrimSpace(wrongAnswer),
		strings.TrimSpace(correctAnswer),
		strings.TrimSpace(subtopic),
	)
}

func fallbackExplanation(question, wrongAnswer, correctAnswer, subtopic string) string {
	return fmt.Sprintf(
		"We are having high traffic right now, so a full AI explanation is temporarily unavailable.\n\n"+
			"Question: %s\n"+
			"Your answer: %s\n"+
			"Correct answer: %s\n"+
			"Subtopic: %s\n\n"+
			"Quick guidance: compare your working with the correct answer step by step and check for sign errors, formula selection, and arithmetic slips. Please retry in a moment for a full step-by-step explanation.",
		strings.TrimSpace(question),
		strings.TrimSpace(wrongAnswer),
		strings.TrimSpace(correctAnswer),
		strings.TrimSpace(subtopic),
	)
}
