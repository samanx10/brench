package llm

import "strings"

// PromptSets are the built-in prompts. Long prompts stress prefill (TTFT),
// short ones isolate decode speed.
var PromptSets = map[string]string{
	"short":  "Write one sentence about the sea.",
	"medium": "Explain, in about three paragraphs, how a hash map works, what a collision is, and two common ways to resolve collisions. Use plain language a new programmer can follow.",
	"long":   longPrompt(),
}

func longPrompt() string {
	para := "A load balancer sits in front of a pool of servers and decides which one handles each request. " +
		"Round robin hands requests out in turn; least connections prefers the server with the fewest open requests; " +
		"consistent hashing keeps a given key on the same server so caches stay warm. Health checks remove failed servers, " +
		"and connection draining lets a server finish its work before it is taken out of the pool. "
	return "Read the notes below, then summarise them in five bullet points and name one trade-off of each strategy.\n\n" +
		strings.Repeat(para, 12)
}
