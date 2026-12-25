# 5. Support is a decision tree, then a small RAG, then a refusal
Status: accepted

**Decision.** Selectable options and keyword routing answer from read-only tools (order, rider ETA, order events). Unmatched text goes to a BM25 search over a small FAQ; below the relevance threshold the answer is a fixed refusal. Off-topic questions never reach an LLM.
**Consequences.** Cheap, deterministic, and answers can only state what a tool returned. See SUPPORT.md.
