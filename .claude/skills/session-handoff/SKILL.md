---
name: session-handoff
description: Wrap up a work session so the next Claude session can continue cheaply — update docs/PROGRESS.md, DECISIONS.md, synced product docs, then commit. Use at the end of every task or when the user says "wrap up", "save progress" or "handoff".
---

# Session handoff

1. **Verify:** `go vet ./... && go test -race ./...`. Don't hand off red tests without saying so in the log.
2. **`docs/PROGRESS.md`:**
   - Tick finished backlog items (⬜ → ✅, or 🟡 for partly done, with a 5-word note).
   - Update **Next up** to the exact next item number.
   - Update "Implemented tables" and "Implemented endpoints" (short lists).
   - Add **one line** to the Session log: `YYYY-MM-DD — what was done; anything blocked`.
3. **`docs/DECISIONS.md`:** append an entry for any non-obvious choice (library, schema deviation, trade-off).
4. **Product docs:** if `docs/product/*.md` changed, tell the user to copy them into the frontend repo, or do it if that repo is in the session.
5. **API contract:** make sure `api/openapi.yaml` covers new endpoints. The frontend relies on it.
6. **Commit:** conventional commit message (`feat(fees): …`), then push the working branch.
7. Keep all edits short. These files are read at the start of every session, so every extra line costs tokens forever.
