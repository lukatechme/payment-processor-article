# Payment Processor Prompt Experiment

This folder is the working material for an article about how different prompt requirements change the shape of generated Go code.

Article: [The One Sentence That Made the Codex Write Better Code](https://lukatech.substack.com/p/the-one-sentence-that-made-the-codex)

The task in every attempt is the same at a high level: implement a payment processing module in Go around this interface:

```go
type PaymentProcessor interface {
    Process(ctx context.Context, payment Payment) error
}
```

The experiment changes only the prompt. Each attempt gives Codex and Claude the same `prompt.md`, then compares the Go implementation each tool produced.

## Folder Layout

```text
README.md
attempt-1/
  prompt.md
  codex/
  claude/
attempt-2/
  prompt.md
  codex/
  claude/
attempt-3/
  prompt.md
  codex/
  claude/
```

Each `attempt-N/prompt.md` contains the full requirements for that attempt. Do not treat this README as the requirements source; it only summarizes how the prompts evolved.

The `codex/` and `claude/` directories contain only the Go files generated from that attempt's prompt.

## Attempt Progression

| Attempt | Requirement change |
| --- | --- |
| `attempt-1` | Starts with a broad payment processor task and general production-code expectations. |
| `attempt-2` | Adds explicit behavior requirements for the processor. See `attempt-2/prompt.md` for the exact list. |
| `attempt-3` | Adds architectural constraints around feature independence and context handling. See `attempt-3/prompt.md` for the exact wording. |

Within each attempt, Codex and Claude used the same prompt, so there is one shared `prompt.md` per attempt.

## Repeating The Experiment

1. Pick an attempt, for example `attempt-2`.
2. Start Codex or Claude in a fresh empty working directory.
3. Provide only the contents of that attempt's `prompt.md`.
4. Let the tool generate the implementation.
5. Save only the generated Go files in a new comparison folder.
6. Compare the new output against the captured `codex/` and `claude/` directories.
