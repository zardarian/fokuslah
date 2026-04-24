part 1
I keep the weakness calculation synchronously, but I would change the method.

The junior engineer ran the weakness calculation on the fly by selecting on the attempts table which will have problem when it hits 50.000 users doing 20 attempts per day.

I would suggests using an aggregation table to keep the weakness calculation on each attempts by using upsert into `user_subtopic_performance`. This will trade the read-time into write-time. which will be better when it hits 50.000 users.

We should consider using asynchronous on the future when we hit a threshold where the write-time also become a latency, we may add a queue and worker to run the db write asynchronously. the trade-off is system complexity and there might be a case when the users already accessing the weakness, but the process is not done. This will also need a retry mechanism where the worker might possibly having an error.

part 2
Problems & solutions:
1. No caching, this will solve 2 issues. token costs and response time. with cache the same subtopic,question,wrong answer,correct answer. We can check to cache first before we're hitting the LLM. This way, no additional token cost to the same input, and the user will receive the response quicker.
2. No timeout and retry, we should consider this if we're hitting an external service. because we know LLM can take so much time to give reasoning, and sometimes we need to retry hitting the LLM. This happens on peak traffic hours
3. No fallback when LLM service is down. This can be solve by adding a stale cache to get the old explanation in case the TTL on fresh cache already expired. If nothing found on stale cache, we need to return a clear error response
4. Prompt is too short and not specific enough. Build a prompt so that the explanation can be consistent

If LLM provider goes down at 9pm Sunday (peak usage):
1. First the service will check on a fresh cache. If it exists, users will get the immediate response
2. If not on the fresh cache, the service will try to call LLM provider with timeout and retries
3. If LLM provider still fails, the service will try to get response from stale cache
4. If Stale cache is not exists, the service will return a safe fallback explanation

part 3
I would describe the bug like this: two score updates can run at the same time for the same student.
1. The student answers on mobile and web together.
2. Both requests read the latest attempts almost at the same time.
3. Because the reads are not isolated, they can see slightly different data.
4. Both calculate a score and try to save it.
5. The older calculation can win the race and overwrite the newer one, so the score suddenly looks worse even after a good streak.

My fix is to make the update run inside one transaction and lock the student's readiness row.
1. First, make sure the `user_readiness` row exists.
2. Then lock that row with `FOR UPDATE`.
3. Read the latest 15 attempts.
4. Calculate the score.
5. Save the result before the transaction ends.

Why I think this is the right fix:
1. It keeps updates for the same student in order.
2. It does not need a new queue or worker.
3. The change is small enough to ship safely at night.
4. The lock only applies to one student row, so it should not block the whole system.

There is also a second bug that is not about concurrency.
1. The old formula always divides by 15, even when the student has fewer than 15 attempts.
2. That makes early scores look too low.
3. For example, if a student gets 8 correct out of 10, the score should reflect those 10 attempts, not act like they had 15.

At scale, I would still keep this synchronous for now, but I would keep the implementation simple.
1. Use an index on `attempts(user_id, created_at desc)` so the latest-15 query stays fast.
2. Keep the calculation inside the same request path for now.
3. If write latency starts hurting us later, then I would move it to an async worker.

For the deployment call, I would ship it now, not wait until morning.
1. This is a real correctness bug, not just a nice-to-have improvement.
2. The fix is narrow and low-risk.
3. I would canary it first and watch lock wait time, DB latency, and error rate.
4. If anything looks off, I would roll it back quickly.