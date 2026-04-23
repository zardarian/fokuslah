part 1
I keep the process synchronously because it allows us to get the latest feedback attempts, simple UI request response, and the students get value immediately after they finished a session

What I changed is, rather than we calculate the weakness on the fly. I proposed to use a new table user_subtopic_performance to store the latest weakness data on each subtopic per user.
This will improve the read time, but increasing the write time because each session after inserting attempts, we're also upserting into user_subtopic_performance

When should we consider using asynchronous ? when the writing becomes heavier. if this happens i would consider using queue/worker to run the writing asynchronously.

part 2