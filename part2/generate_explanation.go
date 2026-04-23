type LLMClient interface {
	Generate(ctx context.Context, prompt string) (string, error)
}

func (c *OpenAIClient) Generate(ctx context.Context, prompt string) (string, error) {
	resp, err := c.client.CreateChatCompletion(ctx,
		openai.ChatCompletionRequest{
			Model: "gpt-4",
			Messages: []openai.ChatCompletionMessage{
				{
					Role:    openai.ChatMessageRoleUser,
					Content: prompt,
				},
			},
			MaxTokens: 1000,
		},
	)
	if err != nil {
		return "", err
	}
	return resp.Choices[0].Message.Content, nil
}

func GenerateExplanation(ctx context.Context, question, wrongAnswer, correctAnswer, subtopic string, cache Cache, llmClient LLMClient) (string, error) {
	// Context with timeout to prevent long-running requests
	// This prevents resource exhaustion and ensures timely responses
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// Implement caching to avoid redundant LLM calls for the same question and wrong answer
	// This improves performance and reduces costs by reusing previously generated explanations
	cacheKey := fmt.Sprintf("explanation:%s:%s", question, wrongAnswer)
	if cached, err := cache.Get(ctx, cacheKey); err == nil {
		return cached, nil
	}

	// Build a detailed prompt for the LLM to generate a comprehensive explanation
	// This ensures that the generated explanation is relevant and informative for the student's specific mistake
	prompt := buildPrompt(question, wrongAnswer, correctAnswer, subtopic)

	// Generate explanation using the LLM client
	// This abstracts away the details of the LLM API and allows for easier testing and future changes to the LLM provider
	explanation, err := llmClient.Generate(ctx, prompt)
	if err != nil {
		return "", err
	}
	// Store the generated explanation in cache for future use
	// This allows for quick retrieval of explanations for the same question and wrong answer in the future, improving performance
	cache.Set(ctx, cacheKey, explanation, time.Hour)

	return explanation, nil
}

func buildPrompt(question, wrongAnswer, correctAnswer, subtopic string) string {
	// This prompt is designed to elicit a clear and concise explanation from the LLM, tailored to the student's specific mistake and the subtopic they are struggling with
	return fmt.Sprintf(`
		You are a helpful math tutor for a 16-year-old Malaysian student preparing for SPM.

		Explain clearly and simply.

		Question:
		%s

		Student's wrong answer:
		%s

		Correct answer:
		%s

		Subtopic:
		%s

		Instructions:
		1. Briefly explain why the student's answer is wrong
		2. Identify the likely mistake (e.g. sign error, wrong formula)
		3. Show the correct step-by-step solution
		4. Keep explanation simple and not too long
		5. Use friendly and encouraging tone
	`, question, wrongAnswer, correctAnswer, subtopic)
}