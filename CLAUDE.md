# CLAUDE.md — ServerS5A3 AI Contributor Entrypoint

Before investigating bugs or modifying code in this repository, read:

1. **[`Docs/AI_AGENT_BUGFIX_GUIDE.md`](Docs/AI_AGENT_BUGFIX_GUIDE.md)** — Primary architecture map, symptom-to-opcode/file lookup table, 5 critical runtime/protocol redlines, read-only live debugging rules, and build/test commands.
2. **[`AGENTS.md`](AGENTS.md)** — Repository boundaries (`python scripts/check_server_boundary.py`), validation rules, and Docker runtime conventions.

## Critical Quick Rules
- **Go 1.27 SQL Deadlock Guard**: When building with Go 1.27-devel, always pass `-tags go127_sql_bypass -ldflags="-checklinkname=0"` (`go-server/cmd/server/dnf90/go127_sql_fix.go`).
- **Leaf-Lock Discipline**: Go `sync.Mutex` is non-reentrant. Never call locking helpers (e.g. `storeMode0Cache`) or external session locks while holding leaf locks (`mode0CacheMu`); use `*Locked` internal methods.
- **Native Plugin Architecture**: `DNF.exe` is 32-bit x86. Build `resource-recipes/client-features-native/plugins/BotPartyAI/BotPartyAI.cpp` exclusively with MSVC x86 (`build_bot_party_ai.bat`).
- **Zero-Downtime & Secret Hygiene**: Never restart a live game container or send `SIGQUIT` while players are connected. Never commit binaries, `Script.pvf`, IPs, passwords, keys, or tokens.
