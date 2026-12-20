# BotPartyAI (`BotPartyAI.dll`)

Native x86 client companion plugin for V221 `DNF.exe`, paired with `go-server/internal/services/dnfbridge/bot_ecosystem_party.go`.

## Overview

When a player forms a town party with virtual bot players (`ch10` ecosystem bots) and enters a dungeon:
1. `DNF90Server` sends a custom `0x7F31` (`BPA1` v2) companion roster payload containing each bot teammate's `baseJob`, `growType`, `wakeType`, `level`, UTF-8 name, 10-slot avatar indices, and weapon index.
2. `BotPartyAI.dll` receives `0x7F31` via `DNF.exe`'s packet dispatch hook and spawns matching local APC companions inside the dungeon room through native `CreatePlayerAPC`, `CAvatarInventory::Clear`, `AvatarItemSpecCtor`, and `CAvatarInventory::EquipAvatar` (avoiding heap double-free across channel/Arena transitions).
3. `BotPartyAI.dll` is loaded alongside `DpsMeter.dll` / `CombatPower.dll` via `GameGaurd.ini` `[Plugins]` and can be pushed incrementally to players through `PurpleMagic/scripts/publish_client_hotupdate.py`.

## Build

Requires Visual Studio (MSVC x86 toolset `vcvars32.bat`):

```bat
build_bot_party_ai.bat
```

Or build all native client plugins together from `resource-recipes/client-features-native`:

```bat
..\build_plugins.bat
```
