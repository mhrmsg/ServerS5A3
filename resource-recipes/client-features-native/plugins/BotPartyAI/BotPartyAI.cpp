// BotPartyAI.cpp — 90CN V221 Native Client Companion Plugin (Option B, v2.5)
// Loaded automatically by RS.dll via GameGaurd.ini [Plugins] -> ClientPatchPluginInit().
// Zero modification to DNF.exe or Script.pvf on disk (preserves ExeSha256 & PvfSha256).

#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <stdint.h>
#include <stdio.h>
#include <stdarg.h>
#include <string.h>
#include <wchar.h>

namespace {

constexpr uint16_t kOpcodeBotPartyAI      = 0x7F31;
constexpr uint32_t kWireMagicBPA1         = 0x31415042u; // "BPA1"
constexpr uint16_t kWireVersion           = 2;
constexpr uint32_t kWirePacketBytes       = 512;
constexpr uint8_t  kActionSpawn           = 1;
constexpr uint8_t  kActionClear           = 2;
constexpr uint8_t  kActionSyncPartyBots   = 3;
constexpr unsigned kMaxCompanions         = 3;
constexpr unsigned kMaxAvatarSlots        = 12;
constexpr unsigned kMaxSpawnRetries       = 10;
constexpr uint16_t kVirtualBotIdFloor     = 45000;
constexpr int      kEquipSlotWeapon       = 0x0C;
constexpr int      kEquipSlotAutoFromSpec = 0x1A;

// Verified V221 DNF.exe (ImageBase = 0x00400000) native addresses
constexpr uintptr_t kAddrExeImageBase           = 0x00400000;
constexpr uintptr_t kAddrFeatureGate            = 0x06EA8000;
constexpr uintptr_t kAddrPacketPreDispatch      = 0x0251E3A8; // E8 23 B7 24 FE (call 0x00769AD0)
constexpr uintptr_t kAddrGetController          = 0x01FA2790; // void* __cdecl()
constexpr uintptr_t kAddrRegisterS2CHandler     = 0x0251E280; // void __thiscall(void* ctrl, unsigned op, void* fn, unsigned arg)
constexpr uintptr_t kAddrStreamPtrGlobal        = 0x057F9AD0; // void*
constexpr uintptr_t kAddrStreamLenGlobal        = 0x057F9AD4; // unsigned
constexpr uintptr_t kAddrReadPacketBytes        = 0x037E8430; // void __cdecl(void* dst, unsigned len)
constexpr uintptr_t kAddrGetRoleActor           = 0x029610E0; // void* __cdecl()
constexpr uintptr_t kAddrCharacGetName          = 0x027F5ED0; // const wchar_t* __thiscall(void*)
constexpr uintptr_t kAddrCharacSetName          = 0x027F5EE0; // void __thiscall(void*, const wchar_t*)
constexpr uintptr_t kAddrCStringAssignW         = 0x037E3000; // void __thiscall(void* cstr, const wchar_t*)
constexpr uintptr_t kAddrWStringAssign          = 0x0045FDA0; // void* __thiscall(void* wstr, const wchar_t* ptr, uint32_t len)
constexpr uintptr_t kAddrUIManagerGlobal        = 0x056A3798; // void*
constexpr uintptr_t kAddrGetChatWindow          = 0x03810650; // void* __thiscall(void* uiMgr)
constexpr uintptr_t kAddrChatSystemMessage      = 0x02A00580; // void __thiscall(void* chat, const wchar_t*, unsigned, unsigned, int, int, int, int, int)
constexpr uintptr_t kAddrPartyManagerGlobal     = 0x056A3768; // CParty*
constexpr uintptr_t kAddrUDPManagerGlobal       = 0x056A3790; // CUDPNetworkManager*
constexpr uintptr_t kAddrUDPSocketTableGlobal   = 0x066D27E8; // int[8]
constexpr uintptr_t kAddrPartyGetLocalSlot      = 0x02974420; // int __thiscall(void* partyMgr)
constexpr uintptr_t kAddrPartySetPeerReady11C   = 0x029749F0; // void __thiscall(void* partyMgr, int slot, int ready)
constexpr uintptr_t kAddrGetLocalPartyRecord    = 0x0296E590; // void* __cdecl()
constexpr uintptr_t kAddrUDPSetSlotStatus       = 0x032991E0; // void __thiscall(void* udpMgr, int slot, int status, int refreshUI)
constexpr uintptr_t kAddrNotifyPeerConnectedUI  = 0x027253E0; // void __cdecl(int slot, int connected)
constexpr uintptr_t kAddrGetDungeonLoadingMgr   = 0x0139FA80; // void* __cdecl()
constexpr uintptr_t kAddrSetPeerLoadingProgress = 0x0139F1D0; // void __thiscall(void* mgr, int slot, int pct)

// True V221 Player-APC Engine (`aicharacter/aicharacter.lst` = 0x06746314, verified via live CUserCharac vtables!)
constexpr uintptr_t kAddrPlayerAPCLstTable      = 0x06746314; // Real aicharacter.lst (0x06744958 is monster.lst!)
constexpr uintptr_t kAddrLstTableLookup         = 0x039047B0; // const wchar_t* __thiscall(void* table, uint32_t id)
constexpr uintptr_t kAddrPendingAPCListHead     = 0x056CB740; // std::list::_Myhead (0x056CB738 + 8)
constexpr uintptr_t kAddrPendingAPCListSize     = 0x056CB744; // std::list::_Mysize (0x056CB738 + 12)
constexpr uintptr_t kAddrProcessPendingAPCs     = 0x02658880; // void __cdecl() — drains [0x056CB738] ([node+0x0C]=apcCode, [node+0x10]=lv)
constexpr uintptr_t kAddrCreatePlayerAPC        = 0x030C5F30; // void* __cdecl(uint32_t apcCode) — instantiates exact Job 0..14 CUserCharac
constexpr uintptr_t kAddrSetPlayerAPCLevel      = 0x0274CC50; // void __thiscall(void* userCharac, int level) -> [actor+0x6FA8]
constexpr uintptr_t kAddrPlayerAPCInitFromSpec  = 0x02765020; // bool __thiscall(void* userCharac) — parses .aic, sets [actor+0xD98], equips .aic items
constexpr uintptr_t kAddrPlayerAPCNameCallSite  = 0x027658D7; // E8 C4 A4 CF FD (call 0x0045FDA0 writing [actor+0xD98] overhead floating nameplate!)

// Dynamic CUserCharac native PVF item factory, CAvatarInventory ([actor+0x64BC]), & weapon mounting
// (Exact 1:1 native sequence verified from CUserCharac::InitAPCFromSpec 0x02765D4F..0x027662C4 — zero double-free!)
constexpr uintptr_t kAddrDataManagerGlobal      = 0x056A36E8; // CDataManager*
constexpr uintptr_t kAddrGetItemScript          = 0x03754450; // void* __thiscall(void* dataMgr, uint32_t itemId, int flag)
constexpr uintptr_t kAddrGetItemRngSeed         = 0x03283780; // int __cdecl(int seedPtrOrZero)
constexpr uintptr_t kAddrItemSpecCtor           = 0x024319C0; // void* __thiscall(void* buf, int rngSeed) [ret 4]
constexpr uintptr_t kAddrAvatarSpecCtor         = 0x02434AF0; // void* __thiscall(void* buf, 23 int args) [ret 0x5C]
constexpr uintptr_t kAddrItemSpecDtor           = 0x00985650; // void __thiscall(void* buf)
constexpr uintptr_t kAddrCreateItemFromPVF      = 0x02A32B30; // void* __cdecl(uint32_t itemId, void* specPtr, int a3, int a4)
constexpr uintptr_t kAddrAvatarInvClear         = 0x025F3F10; // void __thiscall(void* avatarInv) — clears [inv+0x58] & [actor+0x3408] atomically
constexpr uintptr_t kAddrAvatarInvEquipSlot     = 0x025F04E0; // bool __thiscall(void* avatarInv, uint32_t slotIdx, void* avItem, int a3, int a4) [ret 0x10]

#pragma pack(push, 1)
struct WireCompanionEntry {
    uint32_t puppetItemId;
    uint32_t carrierApcCode;
    uint32_t targetApcCode;
    uint16_t botCharId;
    uint8_t  botLevel;
    uint8_t  botJob;
    uint8_t  botGrowType;
    uint8_t  avatarCount;
    uint16_t flags;
    uint32_t weaponItemId;
    uint32_t avatarItemIds[kMaxAvatarSlots];
    wchar_t  nameUtf16[32];
    uint8_t  reserved[24];
};

struct WirePacketBPA1 {
    uint32_t           magic;
    uint16_t           version;
    uint8_t            action;
    uint8_t            count;
    uint32_t           runGeneration;
    uint32_t           dungeonId;
    WireCompanionEntry entries[kMaxCompanions];
    uint8_t            trailerReserved[16];
};
#pragma pack(pop)

static_assert(sizeof(WireCompanionEntry) == 160, "WireCompanionEntry must be 160 bytes");
static_assert(sizeof(WirePacketBPA1) == 512, "WirePacketBPA1 must be 512 bytes");

struct CompanionRuntimeSlot {
    uint32_t puppetItemId;
    uint32_t carrierApcCode;
    uint32_t targetApcCode;
    uint16_t botCharId;
    uint8_t  botLevel;
    uint8_t  botJob;
    uint8_t  botGrowType;
    uint8_t  avatarCount;
    uint32_t weaponItemId;
    uint32_t avatarItemIds[kMaxAvatarSlots];
    wchar_t  botName[32];
    wchar_t  origApcName[64];
    void*    boundActor;
    void*    lastEquippedActor;
    unsigned spawnAttempts;
    DWORD    lastAttemptAt;
    bool     spawnConfirmed;
};

using LstTableLookupFn       = const wchar_t* (__thiscall*)(void*, uint32_t);
using ProcessPendingAPCsFn   = void           (__cdecl*)();
using CreatePlayerAPCFn      = void*          (__cdecl*)(uint32_t);
using PlayerAPCInitSpecFn    = bool           (__thiscall*)(void*);
using ChatSystemMessageFn    = void           (__thiscall*)(void*, const wchar_t*, unsigned, unsigned, int, int, int, int, int);

static HMODULE              g_selfModule             = nullptr;
static bool                 g_debugLogEnabled        = false;
static wchar_t              g_logFilePath[MAX_PATH]  = {};
static DWORD                g_uiThreadId             = 0;
static UINT_PTR             g_uiTimerId              = 0;
static bool                 g_inTick                 = false;
static void*                g_registeredController   = nullptr;
static uint8_t*             g_trampolinePage         = nullptr;
static LstTableLookupFn     g_origLstTableLookup     = nullptr;
static ProcessPendingAPCsFn g_origProcessPendingAPCs = nullptr;
static CreatePlayerAPCFn    g_origCreatePlayerAPC    = nullptr;
static PlayerAPCInitSpecFn  g_origPlayerAPCInitSpec  = nullptr;
static ChatSystemMessageFn  g_origChatSystemMessage  = nullptr;

// Pending wire command
static bool                 g_hasPendingCommand = false;
static uint8_t              g_pendingAction     = 0;
static uint8_t              g_pendingCount      = 0;
static uint32_t             g_pendingRunGen     = 0;
static uint32_t             g_pendingDungeonId  = 0;
static DWORD                g_pendingReceivedAt = 0;
static CompanionRuntimeSlot g_pendingSlots[kMaxCompanions] = {};

// Active dungeon run state (owned strictly by uiThread)
static uint32_t             g_activeRunGen          = 0;
static uint32_t             g_activeDungeonId       = 0;
static unsigned             g_activeCount           = 0;
static int                  g_spawningSlotIndex     = -1;
static int                  g_waitingConfirmSlot    = -1;
static void*                g_initializingActor     = nullptr;
static int                  g_initializingSlot      = -1;
static DWORD                g_runStartedAt          = 0;
static DWORD                g_lastConfirmedStepAt   = 0;
static bool                 g_announcedInChat       = false;
static CompanionRuntimeSlot g_activeSlots[kMaxCompanions] = {};

// Town party virtual bot UIDs + leave-notice suppression window
static uint16_t             g_syncedPartyBotIds[kMaxCompanions] = {};
static unsigned             g_syncedPartyBotCount               = 0;
static DWORD                g_suppressLeaveNoticeUntil          = 0;

extern "C" uintptr_t g_prevFeatureGate = 0;

static void DebugLog(const char* fmt, ...) {
    if (!g_debugLogEnabled || !g_logFilePath[0]) {
        return;
    }
    HANDLE h = CreateFileW(
        g_logFilePath,
        FILE_APPEND_DATA,
        FILE_SHARE_READ | FILE_SHARE_WRITE,
        nullptr,
        OPEN_ALWAYS,
        FILE_ATTRIBUTE_NORMAL,
        nullptr);
    if (h == INVALID_HANDLE_VALUE) {
        return;
    }
    char line[640];
    SYSTEMTIME st{};
    GetLocalTime(&st);
    int prefix = _snprintf_s(
        line, sizeof(line), _TRUNCATE,
        "[%02u:%02u:%02u.%03u][T%lu] ",
        st.wHour, st.wMinute, st.wSecond, st.wMilliseconds, GetCurrentThreadId());
    if (prefix < 0) {
        prefix = 0;
    }
    va_list ap;
    va_start(ap, fmt);
    int body = _vsnprintf_s(line + prefix, sizeof(line) - prefix, _TRUNCATE, fmt, ap);
    va_end(ap);
    if (body < 0) {
        body = (int)strlen(line + prefix);
    }
    size_t total = (size_t)(prefix + body);
    if (total + 2 < sizeof(line)) {
        line[total++] = '\r';
        line[total++] = '\n';
        line[total] = '\0';
    }
    DWORD written = 0;
    WriteFile(h, line, (DWORD)total, &written, nullptr);
    CloseHandle(h);
}

static bool IsReadable(const void* ptr, size_t bytes) {
    if (!ptr || bytes == 0) {
        return false;
    }
    uintptr_t cur = reinterpret_cast<uintptr_t>(ptr);
    uintptr_t end = cur + bytes;
    if (end < cur) {
        return false;
    }
    while (cur < end) {
        MEMORY_BASIC_INFORMATION mbi{};
        if (VirtualQuery(reinterpret_cast<const void*>(cur), &mbi, sizeof(mbi)) != sizeof(mbi)) {
            return false;
        }
        if (mbi.State != MEM_COMMIT) {
            return false;
        }
        const DWORD badProt = PAGE_NOACCESS | PAGE_GUARD;
        if ((mbi.Protect & badProt) != 0) {
            return false;
        }
        const DWORD okMask = PAGE_READONLY | PAGE_READWRITE | PAGE_WRITECOPY |
                             PAGE_EXECUTE_READ | PAGE_EXECUTE_READWRITE | PAGE_EXECUTE_WRITECOPY;
        if ((mbi.Protect & okMask) == 0) {
            return false;
        }
        uintptr_t regionEnd = reinterpret_cast<uintptr_t>(mbi.BaseAddress) + mbi.RegionSize;
        if (regionEnd <= cur) {
            return false;
        }
        cur = regionEnd;
    }
    return true;
}

static bool SafeWideEquals(const wchar_t* a, const wchar_t* b, size_t maxLen = 63) {
    if (!a || !b || !IsReadable(a, sizeof(wchar_t)) || !IsReadable(b, sizeof(wchar_t))) {
        return false;
    }
    for (size_t i = 0; i < maxLen; ++i) {
        if (!IsReadable(a + i, sizeof(wchar_t)) || !IsReadable(b + i, sizeof(wchar_t))) {
            return false;
        }
        if (a[i] != b[i]) {
            return false;
        }
        if (a[i] == L'\0') {
            return true;
        }
    }
    return true;
}

static void SafeWideCopy(wchar_t* dst, size_t dstCap, const wchar_t* src) {
    if (!dst || dstCap == 0) {
        return;
    }
    dst[0] = L'\0';
    if (!src || !IsReadable(src, sizeof(wchar_t))) {
        return;
    }
    size_t i = 0;
    for (; i + 1 < dstCap; ++i) {
        if (!IsReadable(src + i, sizeof(wchar_t))) {
            break;
        }
        wchar_t ch = src[i];
        if (ch == L'\0') {
            break;
        }
        dst[i] = ch;
    }
    dst[i] = L'\0';
}

static const wchar_t* ExtractMsvcWstringPtr(const void* wstrAddr) {
    if (!IsReadable(wstrAddr, 0x1C)) {
        return nullptr;
    }
    const auto* base = reinterpret_cast<const char*>(wstrAddr);
    uint32_t cap = *reinterpret_cast<const uint32_t*>(base + 0x18);
    const wchar_t* ptr = (cap >= 8)
        ? *reinterpret_cast<const wchar_t* const*>(base + 0x04)
        : reinterpret_cast<const wchar_t*>(base + 0x04);
    if (!ptr || !IsReadable(ptr, sizeof(wchar_t)) || ptr[0] == L'\0') {
        return nullptr;
    }
    return ptr;
}

static const wchar_t* LookupPlayerApcPath(uint32_t apcCode) {
    if (apcCode == 0 || !g_origLstTableLookup) {
        return nullptr;
    }
    const wchar_t* path = g_origLstTableLookup(reinterpret_cast<void*>(kAddrPlayerAPCLstTable), apcCode);
    if (!path || !IsReadable(path, sizeof(wchar_t)) || path[0] == L'\0') {
        return nullptr;
    }
    return path;
}

static void ResetActiveRunState() {
    g_activeRunGen        = 0;
    g_activeDungeonId     = 0;
    g_activeCount         = 0;
    g_spawningSlotIndex   = -1;
    g_waitingConfirmSlot  = -1;
    g_initializingActor   = nullptr;
    g_initializingSlot    = -1;
    g_runStartedAt        = 0;
    g_lastConfirmedStepAt = 0;
    g_announcedInChat     = false;
    memset(g_activeSlots, 0, sizeof(g_activeSlots));
}

static void* GetLocalRoleActor() {
    void* role = reinterpret_cast<void*(__cdecl*)()>(kAddrGetRoleActor)();
    if (!IsReadable(role, 0x840)) {
        return nullptr;
    }
    uintptr_t vt = *reinterpret_cast<const uintptr_t*>(role);
    if (!IsReadable(reinterpret_cast<const void*>(vt), 0x868)) {
        return nullptr;
    }
    uint32_t typeMask = *reinterpret_cast<const uint32_t*>(reinterpret_cast<const char*>(role) + 0xA4);
    if ((typeMask & 0x111u) != 0x111u) {
        return nullptr;
    }
    return role;
}

static bool IsFriendlyAICharacter(void* actor, void* roleActor) {
    if (!actor || !roleActor || actor == roleActor || !IsReadable(actor, 0x840)) {
        return false;
    }
    uintptr_t actorVt = *reinterpret_cast<const uintptr_t*>(actor);
    if (!actorVt || !IsReadable(reinterpret_cast<const void*>(actorVt), 0x7C8)) {
        return false;
    }
    uint32_t typeMask = *reinterpret_cast<const uint32_t*>(reinterpret_cast<const char*>(actor) + 0xA4);
    if ((typeMask & 0x111u) != 0x111u) {
        return false;
    }
    uint32_t actorTeam = *reinterpret_cast<const uint32_t*>(reinterpret_cast<const char*>(actor) + 0x828);
    uint32_t roleTeam  = *reinterpret_cast<const uint32_t*>(reinterpret_cast<const char*>(roleActor) + 0x828);
    return actorTeam == roleTeam;
}

static bool IsActorAlreadyBound(const void* actor) {
    if (!actor) {
        return false;
    }
    for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
        if (g_activeSlots[i].boundActor == actor) {
            return true;
        }
    }
    return false;
}

static int MatchSlotByApcCode(uint32_t apcCode) {
    if (g_activeRunGen == 0 || g_activeCount == 0 || apcCode == 0) {
        return -1;
    }
    for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
        const auto& s = g_activeSlots[i];
        if ((s.carrierApcCode != 0 && apcCode == s.carrierApcCode) ||
            (s.targetApcCode != 0 && apcCode == s.targetApcCode)) {
            return static_cast<int>(i);
        }
    }
    return -1;
}

// Updates `[actor + 0x404]` (`CStringW`). NEVER touches `+0xD98` here because non-CUserCharac
// subclasses (town NPCs, monsters, passive objects) do NOT have a `std::wstring` at `+0xD98`!
// (`[CUserCharac + 0xD98]` is updated exclusively at `0x027658D7` where DNF.exe passes `&actor->d98` itself.)
static void DirectAssignActorName(void* actor, const wchar_t* newName) {
    if (!actor || !newName || !newName[0] || !IsReadable(actor, 0x408)) {
        return;
    }
    reinterpret_cast<void(__thiscall*)(void*, const wchar_t*)>(kAddrCStringAssignW)(
        reinterpret_cast<char*>(actor) + 0x404, newName);
}

static void SafeDeletePVFItem(void* item) {
    if (!item || !IsReadable(item, sizeof(void*))) {
        return;
    }
    uintptr_t vt = *reinterpret_cast<const uintptr_t*>(item);
    if (!IsReadable(reinterpret_cast<const void*>(vt), 0x10)) {
        return;
    }
    // Verified at 0x026FCF55 & 0x027660DA: CItem virtual scalar deleting destructor is at vtable + 0x0C!
    auto scalarDel = *reinterpret_cast<void(__thiscall**)(void*, int)>(vt + 0x0C);
    if (IsReadable(reinterpret_cast<const void*>(scalarDel), 4)) {
        scalarDel(item, 1);
    }
}

static void* CreateNativeAvatarPVFItem(uint32_t avatarItemId) {
    if (avatarItemId == 0) {
        return nullptr;
    }
    alignas(16) uint8_t specBuf[0x140];
    memset(specBuf, 0, sizeof(specBuf));

    using AvatarSpecCtorFn = void* (__thiscall*)(
        void*,
        int, int, int, int, int, int, int, int,
        int, int, int, int, int, int, int, int,
        int, int, int, int, int, int, int);

    // Exact 23 arguments (ret 0x5C) from CUserCharac::InitAPCFromSpec (0x02766248..0x02766284)
    void* specPtr = reinterpret_cast<AvatarSpecCtorFn>(kAddrAvatarSpecCtor)(
        specBuf,
        0, 0, 0, 0xFFFF, 0, 0, 0, -1,
        0, 0, 0, 0, 0, 0, 0, 0,
        0, 0, 0, 0, 0, 0, 0);

    void* rawItem = reinterpret_cast<void*(__cdecl*)(uint32_t, void*, int, int)>(kAddrCreateItemFromPVF)(
        avatarItemId, specPtr, 0, 0);

    reinterpret_cast<void(__thiscall*)(void*)>(kAddrItemSpecDtor)(specBuf);

    if (!rawItem || !IsReadable(rawItem, sizeof(void*))) {
        return nullptr;
    }
    uintptr_t itemVt = *reinterpret_cast<const uintptr_t*>(rawItem);
    if (!IsReadable(reinterpret_cast<const void*>(itemVt), 0x34)) {
        return nullptr;
    }
    // Verified at 0x025F0679: item->IsType(1) == true for CAvatarItem
    auto isTypeFn = *reinterpret_cast<bool(__thiscall**)(void*, int)>(itemVt + 0x2C);
    if (!IsReadable(reinterpret_cast<const void*>(isTypeFn), 4) || !isTypeFn(rawItem, 1)) {
        SafeDeletePVFItem(rawItem);
        return nullptr;
    }
    return rawItem;
}

static void* CreateNativeEquipPVFItem(uint32_t equipItemId, int* outEquipSlot) {
    if (outEquipSlot) {
        *outEquipSlot = -1;
    }
    if (equipItemId == 0 || !IsReadable(reinterpret_cast<const void*>(kAddrDataManagerGlobal), sizeof(void*))) {
        return nullptr;
    }
    void* dataMgr = *reinterpret_cast<void* const*>(kAddrDataManagerGlobal);
    if (!IsReadable(dataMgr, 0x20)) {
        return nullptr;
    }
    void* itemScript = reinterpret_cast<void*(__thiscall*)(void*, uint32_t, int)>(kAddrGetItemScript)(
        dataMgr, equipItemId, 1);
    if (!IsReadable(itemScript, 0x468)) {
        return nullptr;
    }
    int equipSlot = *reinterpret_cast<const int*>(reinterpret_cast<const char*>(itemScript) + 0x460);
    if (equipSlot < 0 || equipSlot >= kEquipSlotAutoFromSpec) {
        return nullptr;
    }

    int rngSeed = reinterpret_cast<int(__cdecl*)(int)>(kAddrGetItemRngSeed)(0);
    alignas(16) uint8_t specBuf[0x140];
    memset(specBuf, 0, sizeof(specBuf));

    // Exact native sequence from CUserCharac::InitAPCFromSpec (0x02765D4F..0x02765DA1)
    void* specPtr = reinterpret_cast<void*(__thiscall*)(void*, int)>(kAddrItemSpecCtor)(specBuf, rngSeed);
    void* rawItem = reinterpret_cast<void*(__cdecl*)(uint32_t, void*, int, int)>(kAddrCreateItemFromPVF)(
        equipItemId, specPtr, 1, 0);
    reinterpret_cast<void(__thiscall*)(void*)>(kAddrItemSpecDtor)(specBuf);

    if (!rawItem || !IsReadable(rawItem, sizeof(void*))) {
        return nullptr;
    }
    uintptr_t itemVt = *reinterpret_cast<const uintptr_t*>(rawItem);
    if (!IsReadable(reinterpret_cast<const void*>(itemVt), 0x34)) {
        return nullptr;
    }
    auto isTypeFn = *reinterpret_cast<bool(__thiscall**)(void*, int)>(itemVt + 0x2C);
    if (!IsReadable(reinterpret_cast<const void*>(isTypeFn), 4) || !isTypeFn(rawItem, 2)) {
        SafeDeletePVFItem(rawItem);
        return nullptr;
    }
    if (outEquipSlot) {
        *outEquipSlot = equipSlot;
    }
    return rawItem;
}

static void EquipCompanionRealPlayerGearCore(void* actor, CompanionRuntimeSlot& slot, unsigned slotIdx) {
    if (!actor || !IsReadable(actor, 0x7000)) {
        return;
    }
    uintptr_t vt = *reinterpret_cast<const uintptr_t*>(actor);
    if (!IsReadable(reinterpret_cast<const void*>(vt), 0x7C8)) {
        return;
    }

    unsigned equippedAvatars = 0;
    if (slot.avatarCount > 0) {
        void* avatarInv = *reinterpret_cast<void* const*>(reinterpret_cast<const char*>(actor) + 0x64BC);
        if (IsReadable(avatarInv, 0xC0)) {
            // Clear via CAvatarInventory::Clear (0x025F3F10) so BOTH [avatarInv+0x58] AND [actor+0x3408]
            // stay 100% synchronized with zero dangling pointers on subsequent town/Arena teardown!
            reinterpret_cast<void(__thiscall*)(void*)>(kAddrAvatarInvClear)(avatarInv);

            uintptr_t vecBegin = *reinterpret_cast<const uintptr_t*>(reinterpret_cast<const char*>(avatarInv) + 0x58);
            uintptr_t vecEnd   = *reinterpret_cast<const uintptr_t*>(reinterpret_cast<const char*>(avatarInv) + 0x5C);
            uint32_t  slotCap  = (vecEnd > vecBegin) ? static_cast<uint32_t>((vecEnd - vecBegin) / sizeof(void*)) : 0;

            unsigned limit = slot.avatarCount <= kMaxAvatarSlots ? slot.avatarCount : kMaxAvatarSlots;
            for (unsigned i = 0; i < limit; ++i) {
                uint32_t avId = slot.avatarItemIds[i];
                if (avId == 0) {
                    continue;
                }
                uint32_t invSlot = 3u + equippedAvatars;
                if (invSlot >= slotCap) {
                    break;
                }
                void* avObj = CreateNativeAvatarPVFItem(avId);
                if (!avObj) {
                    continue;
                }
                bool ok = reinterpret_cast<bool(__thiscall*)(void*, uint32_t, void*, int, int)>(kAddrAvatarInvEquipSlot)(
                    avatarInv, invSlot, avObj, 1, 1);
                if (ok) {
                    ++equippedAvatars;
                } else {
                    SafeDeletePVFItem(avObj);
                }
            }
        }
    }

    bool equippedWeapon = false;
    if (slot.weaponItemId != 0) {
        int equipSlot = -1;
        void* wpObj = CreateNativeEquipPVFItem(slot.weaponItemId, &equipSlot);
        if (wpObj && equipSlot == kEquipSlotWeapon) {
            auto equipFn    = *reinterpret_cast<void*(__thiscall**)(void*, void*, int, int, int)>(vt + 0x7B4);
            auto getEquipFn = *reinterpret_cast<void*(__thiscall**)(void*, int)>(vt + 0x7C4);
            if (IsReadable(reinterpret_cast<const void*>(equipFn), 4)) {
                // Exact native sequence from 0x027660C8..0x027660DF: equipFn(actor, wpObj, -1, 0, equipSlot)
                // followed by vtable[+0x0C] scalar deleting destructor on any displaced default .aic weapon!
                void* displaced = equipFn(actor, wpObj, -1, 0, equipSlot);
                if (displaced && displaced != wpObj) {
                    SafeDeletePVFItem(displaced);
                }
                if (IsReadable(reinterpret_cast<const void*>(getEquipFn), 4)) {
                    equippedWeapon = (getEquipFn(actor, kEquipSlotWeapon) == wpObj);
                } else {
                    equippedWeapon = true;
                }
            } else {
                SafeDeletePVFItem(wpObj);
            }
        } else if (wpObj) {
            SafeDeletePVFItem(wpObj);
        }
    }

    slot.lastEquippedActor = actor;
    DebugLog("Equipped real player gear v2.5 on companion[%u] actor=%p uid=%u job=%u grow=%u lv=%u avatars=%u/%u weapon=%u(ok=%d)",
             slotIdx, actor, (unsigned)slot.botCharId, (unsigned)slot.botJob, (unsigned)slot.botGrowType,
             (unsigned)slot.botLevel, equippedAvatars, (unsigned)slot.avatarCount,
             slot.weaponItemId, equippedWeapon ? 1 : 0);
}

static void EquipCompanionRealPlayerGearSafe(void* actor, CompanionRuntimeSlot& slot, unsigned slotIdx) {
    __try {
        EquipCompanionRealPlayerGearCore(actor, slot, slotIdx);
    } __except (EXCEPTION_EXECUTE_HANDLER) {
        slot.lastEquippedActor = actor;
        DebugLog("SEH caught 0x%08lX in EquipCompanionRealPlayerGearSafe slot=%u actor=%p",
                 GetExceptionCode(), slotIdx, actor);
    }
}

// 1. Intercepts `CLstTable::Lookup` (0x039047B0) on REAL `aicharacter/aicharacter.lst` (0x06746314)
static const wchar_t* __fastcall HookedLstTableLookup(void* table, void*, uint32_t id) {
    uint32_t effectiveId = id;
    if (reinterpret_cast<uintptr_t>(table) == kAddrPlayerAPCLstTable &&
        g_activeRunGen != 0 && g_activeCount > 0) {
        for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
            const auto& s = g_activeSlots[i];
            if (s.carrierApcCode != 0 && id == s.carrierApcCode && s.targetApcCode != 0) {
                effectiveId = s.targetApcCode;
                break;
            }
        }
    }
    return g_origLstTableLookup(table, effectiveId);
}

// 2. Intercepts `ProcessPendingAPCSummons` (0x02658880):
//    Rewrites pending `[summon apc]` queue nodes in `0x056CB738` (`[node+0x0C]=apcCode, [node+0x10]=level`)
//    BEFORE `0x0265891A` (duplicate check), `0x0265893E` (`CreatePlayerAPC`), `0x0265897E` (`SetAPCLevel`),
//    and `0x026589B6` (cross-room surviving APC registration)!
static void __cdecl HookedProcessPendingAPCSummons() {
    if (g_activeRunGen != 0 && g_activeCount > 0 &&
        IsReadable(reinterpret_cast<const void*>(kAddrPendingAPCListHead), 8)) {
        uintptr_t head     = *reinterpret_cast<const uintptr_t*>(kAddrPendingAPCListHead);
        uint32_t  listSize = *reinterpret_cast<const uint32_t*>(kAddrPendingAPCListSize);
        if (listSize > 0 && head != 0 && IsReadable(reinterpret_cast<const void*>(head), 0x10)) {
            uintptr_t cur = *reinterpret_cast<const uintptr_t*>(head);
            for (unsigned step = 0; step < 16 && cur != 0 && cur != head; ++step) {
                if (!IsReadable(reinterpret_cast<const void*>(cur), 0x18)) {
                    break;
                }
                uint32_t nodeCode = *reinterpret_cast<const uint32_t*>(cur + 0x0C);
                int matched = MatchSlotByApcCode(nodeCode);
                if (matched < 0 && g_waitingConfirmSlot >= 0 && (unsigned)g_waitingConfirmSlot < g_activeCount &&
                    !g_activeSlots[g_waitingConfirmSlot].boundActor) {
                    matched = g_waitingConfirmSlot;
                }
                if (matched >= 0) {
                    const auto& slot = g_activeSlots[matched];
                    if (slot.targetApcCode != 0 && LookupPlayerApcPath(slot.targetApcCode) != nullptr) {
                        if (nodeCode != slot.targetApcCode) {
                            *reinterpret_cast<uint32_t*>(cur + 0x0C) = slot.targetApcCode;
                            if (slot.botLevel > 0) {
                                *reinterpret_cast<int32_t*>(cur + 0x10) = static_cast<int32_t>(slot.botLevel);
                            }
                            DebugLog("Rewrote pending APC summon node slot=%d carrier=%u -> targetApc=%u lv=%u",
                                     matched, nodeCode, slot.targetApcCode, (unsigned)slot.botLevel);
                        }
                    }
                }
                cur = *reinterpret_cast<const uintptr_t*>(cur);
            }
        }
    }
    g_origProcessPendingAPCs();
}

// 3. Intercepts `CreatePlayerAPC` (0x030C5F30):
//    Instantiates the exact `CUserCharac` C++ class for `Job = (targetApcCode - 1) / 5000` (all 13 playable jobs:
//    0..8, 11=女鬼剑, 12=守护者, 13=魔枪士, 14=女圣职者) both in Room 1 and on Room 2/3/Boss transitions (0x02658629)!
static void* __cdecl HookedCreatePlayerAPC(uint32_t apcCode) {
    int matched = MatchSlotByApcCode(apcCode);
    uint32_t effectiveCode = apcCode;
    if (matched >= 0) {
        uint32_t targetCode = g_activeSlots[matched].targetApcCode;
        if (targetCode != 0 && LookupPlayerApcPath(targetCode) != nullptr) {
            if (effectiveCode != targetCode) {
                DebugLog("Redirected CreatePlayerAPC slot=%d from=%u -> targetApc=%u",
                         matched, effectiveCode, targetCode);
            }
            effectiveCode = targetCode;
        }
    }

    void* actor = g_origCreatePlayerAPC(effectiveCode);

    if (matched >= 0 && actor && IsReadable(actor, 0x7000)) {
        auto& slot = g_activeSlots[matched];
        slot.boundActor = actor;
        if (slot.botLevel > 0) {
            reinterpret_cast<void(__thiscall*)(void*, int)>(kAddrSetPlayerAPCLevel)(
                actor, static_cast<int>(slot.botLevel));
        }
    }
    return actor;
}

// 4. Intercepts `call 0x0045FDA0` at `0x027658D7` inside `CUserCharac::InitAPCFromSpec` right when
//    `[actor + 0xD98]` (the live overhead floating nameplate `std::wstring`) is written, BEFORE UI HUD registration!
static void* __fastcall HookedAssignPlayerAPCDisplayName(
    void* dstWstr, void*, const wchar_t* srcPtr, uint32_t srcLen) {
    void* ownerActor = reinterpret_cast<char*>(dstWstr) - 0xD98;
    int matched = -1;
    if (g_initializingActor && ownerActor == g_initializingActor &&
        g_initializingSlot >= 0 && (unsigned)g_initializingSlot < g_activeCount) {
        matched = g_initializingSlot;
    } else if (g_activeRunGen != 0 && g_activeCount > 0) {
        for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
            if (g_activeSlots[i].boundActor == ownerActor) {
                matched = static_cast<int>(i);
                break;
            }
        }
    }

    if (matched >= 0) {
        auto& slot = g_activeSlots[matched];
        if (!slot.origApcName[0] && srcPtr && IsReadable(srcPtr, sizeof(wchar_t)) &&
            !SafeWideEquals(srcPtr, slot.botName)) {
            SafeWideCopy(slot.origApcName, 64, srcPtr);
        }
        if (slot.botName[0]) {
            uint32_t botLen = static_cast<uint32_t>(wcslen(slot.botName));
            void* res = reinterpret_cast<void*(__thiscall*)(void*, const wchar_t*, uint32_t)>(kAddrWStringAssign)(
                dstWstr, slot.botName, botLen);
            if (IsReadable(ownerActor, 0x408)) {
                reinterpret_cast<void(__thiscall*)(void*, const wchar_t*)>(kAddrCStringAssignW)(
                    reinterpret_cast<char*>(ownerActor) + 0x404, slot.botName);
            }
            return res;
        }
    }
    return reinterpret_cast<void*(__thiscall*)(void*, const wchar_t*, uint32_t)>(kAddrWStringAssign)(
        dstWstr, srcPtr, srcLen);
}

// 5. Intercepts `CUserCharac::InitAPCFromSpec` (0x02765020):
//    Replaces default `.aic` name, avatars, and weapon with the grouped player's exact Name, Avatars, and Weapon
//    on Frame 0 (both on initial Room 1 spawn and on every Room 2/3/Boss transition)!
static bool __fastcall HookedPlayerAPCInitFromSpec(void* self, void*) {
    int matched = -1;
    if (g_activeRunGen != 0 && g_activeCount > 0 && self) {
        for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
            if (g_activeSlots[i].boundActor == self) {
                matched = static_cast<int>(i);
                break;
            }
        }
        if (matched < 0 && g_waitingConfirmSlot >= 0 && (unsigned)g_waitingConfirmSlot < g_activeCount &&
            !g_activeSlots[g_waitingConfirmSlot].boundActor) {
            matched = g_waitingConfirmSlot;
            g_activeSlots[matched].boundActor = self;
        }
    }

    void* prevInitActor = g_initializingActor;
    int   prevInitSlot  = g_initializingSlot;
    if (matched >= 0) {
        g_initializingActor = self;
        g_initializingSlot  = matched;
        if (g_activeSlots[matched].botLevel > 0) {
            reinterpret_cast<void(__thiscall*)(void*, int)>(kAddrSetPlayerAPCLevel)(
                self, static_cast<int>(g_activeSlots[matched].botLevel));
        }
    }

    bool ok = g_origPlayerAPCInitSpec(self);

    g_initializingActor = prevInitActor;
    g_initializingSlot  = prevInitSlot;

    if (matched >= 0 && ok && self && IsReadable(self, 0x7000)) {
        auto& slot = g_activeSlots[matched];
        slot.boundActor = self;
        if (slot.botName[0]) {
            DirectAssignActorName(self, slot.botName);
        }
        EquipCompanionRealPlayerGearSafe(self, slot, static_cast<unsigned>(matched));
    }
    return ok;
}

static void __fastcall HookedCharacSetName(void* self, void*, const wchar_t* incomingName) {
    if (!self || !IsReadable(self, 0x408)) {
        return;
    }
    const wchar_t* finalName = incomingName;
    if (g_activeRunGen != 0 && g_activeCount > 0 && incomingName && IsReadable(incomingName, sizeof(wchar_t))) {
        void* roleActor = GetLocalRoleActor();
        if (self != roleActor) {
            int matched = -1;
            for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
                if (g_activeSlots[i].boundActor == self ||
                    (g_activeSlots[i].origApcName[0] && SafeWideEquals(incomingName, g_activeSlots[i].origApcName))) {
                    matched = static_cast<int>(i);
                    break;
                }
            }
            if (matched >= 0) {
                auto& slot = g_activeSlots[matched];
                if (!slot.origApcName[0] && !SafeWideEquals(incomingName, slot.botName)) {
                    SafeWideCopy(slot.origApcName, 64, incomingName);
                }
                slot.boundActor = self;
                if (slot.botName[0]) {
                    finalName = slot.botName;
                }
            }
        }
    }
    DirectAssignActorName(self, finalName);
}

// Strict read-only GetName hook: NEVER mutates CStringW inside GetName!
static const wchar_t* __fastcall HookedCharacGetName(void* self, void*) {
    if (!self || !IsReadable(self, 0x408)) {
        return L"";
    }
    const wchar_t* cur = *reinterpret_cast<const wchar_t* const*>(reinterpret_cast<const char*>(self) + 0x404);
    if (g_activeRunGen == 0 || g_activeCount == 0) {
        return cur;
    }
    for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
        const auto& slot = g_activeSlots[i];
        if (slot.boundActor == self && slot.botName[0]) {
            return slot.botName;
        }
    }
    if (cur && IsReadable(cur, sizeof(wchar_t))) {
        void* roleActor = GetLocalRoleActor();
        if (roleActor && IsFriendlyAICharacter(self, roleActor)) {
            for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
                auto& slot = g_activeSlots[i];
                if (slot.botName[0] && slot.origApcName[0] && SafeWideEquals(cur, slot.origApcName)) {
                    slot.boundActor = self;
                    return slot.botName;
                }
            }
            if (g_waitingConfirmSlot >= 0 && (unsigned)g_waitingConfirmSlot < g_activeCount &&
                !IsActorAlreadyBound(self)) {
                auto& slot = g_activeSlots[g_waitingConfirmSlot];
                if (!slot.boundActor && slot.botName[0]) {
                    if (!slot.origApcName[0] && !SafeWideEquals(cur, slot.botName)) {
                        SafeWideCopy(slot.origApcName, 64, cur);
                    }
                    slot.boundActor = self;
                    return slot.botName;
                }
            }
        }
    }
    return cur;
}

static bool ShouldSuppressSyntheticPartyLeaveNotice() {
    if (g_activeRunGen != 0 || g_syncedPartyBotCount > 0 || g_hasPendingCommand) {
        return true;
    }
    if (g_suppressLeaveNoticeUntil != 0) {
        int32_t rem = static_cast<int32_t>(g_suppressLeaveNoticeUntil - GetTickCount());
        if (rem > 0) {
            return true;
        }
    }
    return false;
}

static void __fastcall HookedChatSystemMessage(
    void* chat, void*,
    const wchar_t* message, unsigned color, unsigned kind,
    int a4, int a5, int a6, int a7, int a8) {
    if (ShouldSuppressSyntheticPartyLeaveNotice() && message && IsReadable(message, 4 * sizeof(wchar_t))) {
        wchar_t buf[96] = {};
        SafeWideCopy(buf, 96, message);
        if (wcsstr(buf, L"退出队伍") != nullptr || wcsstr(buf, L"队伍已解散") != nullptr) {
            DebugLog("Suppressed synthetic bot-party transition notice");
            return;
        }
    }
    if (g_origChatSystemMessage) {
        g_origChatSystemMessage(chat, message, color, kind, a4, a5, a6, a7, a8);
    }
}

static void PostDungeonSystemNotice(const wchar_t* message) {
    if (!message || !message[0] || !g_origChatSystemMessage) {
        return;
    }
    if (!IsReadable(reinterpret_cast<const void*>(kAddrUIManagerGlobal), sizeof(void*))) {
        return;
    }
    void* uiMgr = *reinterpret_cast<void* const*>(kAddrUIManagerGlobal);
    if (!IsReadable(uiMgr, 0x60)) {
        return;
    }
    void* chat = reinterpret_cast<void*(__thiscall*)(void*)>(kAddrGetChatWindow)(uiMgr);
    if (!IsReadable(chat, 0x40)) {
        return;
    }
    g_origChatSystemMessage(chat, message, 0xFFFFD266u, 0x14u, 0, 0, 0, 0, 0);
}

static void __cdecl BotPartyReceive() {
    unsigned len  = *reinterpret_cast<const unsigned*>(kAddrStreamLenGlobal);
    void*    body = *reinterpret_cast<void* const*>(kAddrStreamPtrGlobal);
    auto readStream = reinterpret_cast<void(__cdecl*)(void*, unsigned)>(kAddrReadPacketBytes);

    if (len == 0) {
        return;
    }
    if (len != kWirePacketBytes || !IsReadable(body, len)) {
        uint8_t sink[256];
        unsigned rem = len;
        while (rem > 0) {
            unsigned chunk = rem > sizeof(sink) ? (unsigned)sizeof(sink) : rem;
            if (!IsReadable(*reinterpret_cast<void* const*>(kAddrStreamPtrGlobal), chunk)) {
                break;
            }
            readStream(sink, chunk);
            rem -= chunk;
        }
        DebugLog("Drained unexpected 0x7F31 payload len=%u (want %u)", len, kWirePacketBytes);
        return;
    }

    WirePacketBPA1 pkt{};
    readStream(&pkt, sizeof(pkt));
    if (pkt.magic != kWireMagicBPA1 || pkt.version != kWireVersion) {
        DebugLog("Ignored 0x7F31 invalid magic=0x%08X ver=%u", pkt.magic, pkt.version);
        return;
    }

    if (pkt.action == kActionSyncPartyBots) {
        g_syncedPartyBotCount = pkt.count <= kMaxCompanions ? pkt.count : kMaxCompanions;
        memset(g_syncedPartyBotIds, 0, sizeof(g_syncedPartyBotIds));
        for (unsigned i = 0; i < g_syncedPartyBotCount; ++i) {
            g_syncedPartyBotIds[i] = pkt.entries[i].botCharId;
        }
        if (g_syncedPartyBotCount > 0) {
            g_suppressLeaveNoticeUntil = GetTickCount() + 15000;
        }
        DebugLog("Received BPA1 v2 SyncPartyBots count=%u firstUid=%u",
                 g_syncedPartyBotCount, g_syncedPartyBotCount ? g_syncedPartyBotIds[0] : 0);
        return;
    }

    if (pkt.action == kActionClear) {
        g_suppressLeaveNoticeUntil = GetTickCount() + 6000;
        g_hasPendingCommand = true;
        g_pendingAction     = kActionClear;
        g_pendingCount      = 0;
        g_pendingRunGen     = pkt.runGeneration;
        g_pendingDungeonId  = 0;
        g_pendingReceivedAt = GetTickCount();
        DebugLog("Received BPA1 v2 Clear runGen=%u", pkt.runGeneration);
        return;
    }

    if (pkt.action == kActionSpawn && pkt.count >= 1 && pkt.count <= kMaxCompanions) {
        if (pkt.runGeneration != 0 &&
            (pkt.runGeneration == g_activeRunGen ||
             (g_hasPendingCommand && g_pendingAction == kActionSpawn && pkt.runGeneration == g_pendingRunGen))) {
            DebugLog("Ignored duplicate BPA1 Spawn for active runGen=%u", pkt.runGeneration);
            return;
        }
        g_suppressLeaveNoticeUntil = GetTickCount() + 20000;
        memset(g_pendingSlots, 0, sizeof(g_pendingSlots));
        for (unsigned i = 0; i < pkt.count; ++i) {
            const auto& src    = pkt.entries[i];
            auto& dst          = g_pendingSlots[i];
            dst.puppetItemId   = src.puppetItemId;
            dst.carrierApcCode = src.carrierApcCode;
            dst.targetApcCode  = src.targetApcCode;
            dst.botCharId      = src.botCharId;
            dst.botLevel       = src.botLevel;
            dst.botJob         = src.botJob;
            dst.botGrowType    = src.botGrowType;
            dst.avatarCount    = src.avatarCount <= kMaxAvatarSlots ? src.avatarCount : kMaxAvatarSlots;
            dst.weaponItemId   = src.weaponItemId;
            memcpy(dst.avatarItemIds, src.avatarItemIds, sizeof(dst.avatarItemIds));
            memcpy(dst.botName, src.nameUtf16, sizeof(dst.botName));
            dst.botName[31]    = L'\0';
        }
        g_pendingAction     = kActionSpawn;
        g_pendingCount      = pkt.count;
        g_pendingRunGen     = pkt.runGeneration;
        g_pendingDungeonId  = pkt.dungeonId;
        g_pendingReceivedAt = GetTickCount();
        g_hasPendingCommand = true;
        DebugLog("Received BPA1 v2 Spawn count=%u runGen=%u dungeon=%u firstTargetApc=%u firstWeapon=%u firstAvCnt=%u",
                 (unsigned)pkt.count, pkt.runGeneration, pkt.dungeonId,
                 pkt.entries[0].targetApcCode, pkt.entries[0].weaponItemId, (unsigned)pkt.entries[0].avatarCount);
    }
}

static bool IsVirtualBotPartyUID(uint16_t uid) {
    if (uid == 0 || uid == 0xFFFFu) {
        return false;
    }
    if (uid >= kVirtualBotIdFloor) {
        return true;
    }
    for (unsigned i = 0; i < g_syncedPartyBotCount && i < kMaxCompanions; ++i) {
        if (g_syncedPartyBotIds[i] == uid) {
            return true;
        }
    }
    for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
        if (g_activeSlots[i].botCharId == uid) {
            return true;
        }
    }
    return false;
}

static void SyncVirtualBotPartySlotsConnected() {
    if (!IsReadable(reinterpret_cast<const void*>(kAddrPartyManagerGlobal), sizeof(void*)) ||
        !IsReadable(reinterpret_cast<const void*>(kAddrUDPManagerGlobal), sizeof(void*)) ||
        !IsReadable(reinterpret_cast<const void*>(kAddrUDPSocketTableGlobal), 8 * sizeof(int))) {
        return;
    }
    void* partyMgr = *reinterpret_cast<void* const*>(kAddrPartyManagerGlobal);
    void* udpMgr   = *reinterpret_cast<void* const*>(kAddrUDPManagerGlobal);
    if (!IsReadable(partyMgr, 0x130) || !IsReadable(udpMgr, 0x20A3A0)) {
        return;
    }
    int selfSlot = reinterpret_cast<int(__thiscall*)(void*)>(kAddrPartyGetLocalSlot)(partyMgr);
    void* localRec = reinterpret_cast<void*(__cdecl*)()>(kAddrGetLocalPartyRecord)();
    const bool hasLocalRec = IsReadable(localRec, 0x50);
    const int* sockTbl = reinterpret_cast<const int*>(kAddrUDPSocketTableGlobal);

    void* loadMgr = reinterpret_cast<void*(__cdecl*)()>(kAddrGetDungeonLoadingMgr)();
    int localLoadPct = 0;
    if (IsReadable(loadMgr, 0x28)) {
        localLoadPct = *reinterpret_cast<const int*>(loadMgr);
        if (localLoadPct < 0) {
            localLoadPct = 0;
        } else if (localLoadPct > 100) {
            localLoadPct = 100;
        }
    } else {
        loadMgr = nullptr;
    }

    for (int slot = 0; slot < 8; ++slot) {
        if (slot == selfSlot) {
            continue;
        }
        uint16_t uid = 0;
        void* member = *reinterpret_cast<void* const*>(
            reinterpret_cast<const char*>(partyMgr) + 0x48 + slot * 4);
        if (IsReadable(member, 0x24)) {
            uid = *reinterpret_cast<const uint16_t*>(
                reinterpret_cast<const char*>(member) + 0x20);
        }
        if ((uid == 0 || uid == 0xFFFFu) && hasLocalRec) {
            uid = *reinterpret_cast<const uint16_t*>(
                reinterpret_cast<const char*>(localRec) + 0x2C + slot * 2);
        }
        if (!IsVirtualBotPartyUID(uid)) {
            continue;
        }

        if (loadMgr && slot < 4 && localLoadPct > 0) {
            int curPeerPct = *reinterpret_cast<const int*>(
                reinterpret_cast<const char*>(loadMgr) + 0x14 + slot * 4);
            if (curPeerPct != localLoadPct) {
                reinterpret_cast<void(__thiscall*)(void*, int, int)>(kAddrSetPeerLoadingProgress)(
                    loadMgr, slot, localLoadPct);
            }
            if (localLoadPct >= 100) {
                reinterpret_cast<void(__thiscall*)(void*, int, int)>(kAddrPartySetPeerReady11C)(
                    partyMgr, slot, 1);
            }
        }

        if (sockTbl[slot] == -1) {
            continue;
        }
        uint32_t curStatus = *reinterpret_cast<const uint32_t*>(
            reinterpret_cast<const char*>(udpMgr) + 0x20A07C + slot * 4);
        uint8_t handshaking = *reinterpret_cast<const uint8_t*>(
            reinterpret_cast<const char*>(udpMgr) + 0x20A369 + slot);

        if (curStatus != 0 || handshaking != 0) {
            reinterpret_cast<void(__thiscall*)(void*, int, int, int)>(kAddrUDPSetSlotStatus)(
                udpMgr, slot, 0, 1);
            *reinterpret_cast<uint8_t*>(reinterpret_cast<char*>(udpMgr) + 0x20A358 + slot) = 1;
            *reinterpret_cast<uint8_t*>(reinterpret_cast<char*>(udpMgr) + 0x20A369 + slot) = 0;
            reinterpret_cast<void(__cdecl*)(int, int)>(kAddrNotifyPeerConnectedUI)(slot, 1);
            DebugLog("Marked virtual bot party slot=%d uid=%u as UDP Connected (prevStatus=%u)",
                     slot, (unsigned)uid, curStatus);
        }
    }
}

static void EnsureHandlerRegisteredOnUIThread() {
    void* ctrl = reinterpret_cast<void*(__cdecl*)()>(kAddrGetController)();
    if (ctrl && ctrl != g_registeredController) {
        reinterpret_cast<void(__thiscall*)(void*, unsigned, void*, unsigned)>(kAddrRegisterS2CHandler)(
            ctrl, kOpcodeBotPartyAI, reinterpret_cast<void*>(&BotPartyReceive), 0);
        g_registeredController = ctrl;
        DebugLog("Registered S2C 0x7F31 v2.5 handler on controller=%p", ctrl);
    }
}

static void BotPartyTickCore() {
    EnsureHandlerRegisteredOnUIThread();
    SyncVirtualBotPartySlotsConnected();

    DWORD now = GetTickCount();

    if (g_hasPendingCommand) {
        if (g_pendingAction == kActionClear) {
            g_hasPendingCommand = false;
            ResetActiveRunState();
            return;
        }
        if (g_pendingAction == kActionSpawn) {
            g_hasPendingCommand = false;
            if (g_pendingRunGen == 0 || g_pendingRunGen != g_activeRunGen) {
                ResetActiveRunState();
                g_activeRunGen        = g_pendingRunGen;
                g_activeDungeonId     = g_pendingDungeonId;
                g_activeCount         = g_pendingCount;
                g_runStartedAt        = g_pendingReceivedAt ? g_pendingReceivedAt : now;
                g_syncedPartyBotCount = 0;
                memcpy(g_activeSlots, g_pendingSlots, sizeof(g_activeSlots));
                DebugLog("Activated dungeon companion runGen=%u count=%u", g_activeRunGen, g_activeCount);
            }
        }
    }

    if (g_activeRunGen == 0 || g_activeCount == 0) {
        return;
    }

    void* roleActor = GetLocalRoleActor();
    if (!roleActor) {
        return;
    }

    // 1. Sequential Confirmed Room-1 Summoning:
    bool allHandled = true;
    if (now - g_runStartedAt >= 450) {
        for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
            auto& slot = g_activeSlots[i];
            if (slot.spawnConfirmed) {
                continue;
            }
            if (slot.boundActor && IsFriendlyAICharacter(slot.boundActor, roleActor) &&
                IsReadable(slot.boundActor, 0x3500)) {
                if (slot.botName[0]) {
                    DirectAssignActorName(slot.boundActor, slot.botName);
                }
                if (slot.lastEquippedActor != slot.boundActor) {
                    EquipCompanionRealPlayerGearSafe(slot.boundActor, slot, i);
                }
                slot.spawnConfirmed = true;
                if (g_waitingConfirmSlot == static_cast<int>(i)) {
                    g_waitingConfirmSlot = -1;
                }
                g_lastConfirmedStepAt = now;
                DebugLog("Confirmed companion[%u] spawned & equipped actor=%p attempts=%u",
                         i, slot.boundActor, slot.spawnAttempts);
                allHandled = false;
                break;
            }
            if (slot.spawnAttempts >= kMaxSpawnRetries) {
                slot.spawnConfirmed = true;
                if (g_waitingConfirmSlot == static_cast<int>(i)) {
                    g_waitingConfirmSlot = -1;
                }
                DebugLog("Gave up summoning companion[%u] after %u attempts", i, slot.spawnAttempts);
                continue;
            }

            allHandled = false;
            if (g_lastConfirmedStepAt != 0 && now - g_lastConfirmedStepAt < 180) {
                break;
            }
            if (slot.lastAttemptAt == 0 || now - slot.lastAttemptAt >= 550) {
                slot.spawnAttempts++;
                slot.lastAttemptAt   = now;
                g_waitingConfirmSlot = static_cast<int>(i);

                uintptr_t roleVt = *reinterpret_cast<const uintptr_t*>(roleActor);
                auto applyConsumable = *reinterpret_cast<void(__thiscall**)(void*, uint32_t)>(roleVt + 0x860);
                if (IsReadable(reinterpret_cast<const void*>(applyConsumable), 4) && slot.puppetItemId != 0) {
                    g_spawningSlotIndex = static_cast<int>(i);
                    __try {
                        applyConsumable(roleActor, slot.puppetItemId);
                    } __except (EXCEPTION_EXECUTE_HANDLER) {
                        DebugLog("SEH caught 0x%08lX inside applyConsumable slot=%u", GetExceptionCode(), i);
                    }
                    g_spawningSlotIndex = -1;
                    DebugLog("Summon attempt #%u companion[%u] carrierItem=%u carrierApc=%u targetApc=%u bound=%p",
                             slot.spawnAttempts, i, slot.puppetItemId, slot.carrierApcCode,
                             slot.targetApcCode, slot.boundActor);
                }
            }
            break;
        }
    } else {
        allHandled = false;
    }

    if (allHandled && !g_announcedInChat) {
        g_announcedInChat = true;
        wchar_t notice[160] = L"[队伍协同] 队员 ";
        for (unsigned i = 0; i < g_activeCount; ++i) {
            if (i > 0) {
                wcscat_s(notice, L"、");
            }
            wcscat_s(notice, g_activeSlots[i].botName[0] ? g_activeSlots[i].botName : L"冒险家");
        }
        wcscat_s(notice, L" 已随同进入地下城作战！");
        PostDungeonSystemNotice(notice);
    }

    // 2. Continuous Nameplate & Room-Transition Guard:
    for (unsigned i = 0; i < g_activeCount && i < kMaxCompanions; ++i) {
        auto& slot = g_activeSlots[i];
        if (!slot.boundActor || !IsFriendlyAICharacter(slot.boundActor, roleActor) ||
            !IsReadable(slot.boundActor, 0x3500)) {
            continue;
        }
        if (slot.botName[0]) {
            const wchar_t* cur404 = *reinterpret_cast<const wchar_t* const*>(
                reinterpret_cast<const char*>(slot.boundActor) + 0x404);
            if (!cur404 || !SafeWideEquals(cur404, slot.botName)) {
                DirectAssignActorName(slot.boundActor, slot.botName);
            }
        }
        if (slot.lastEquippedActor != slot.boundActor) {
            EquipCompanionRealPlayerGearSafe(slot.boundActor, slot, i);
        }
    }
}

static void BotPartySafeTick() {
    if (g_inTick) {
        return;
    }
    if (g_uiThreadId != 0 && GetCurrentThreadId() != g_uiThreadId) {
        return;
    }
    g_inTick = true;
    __try {
        BotPartyTickCore();
    } __except (EXCEPTION_EXECUTE_HANDLER) {
        g_spawningSlotIndex = -1;
        g_initializingActor = nullptr;
        g_initializingSlot  = -1;
        DebugLog("SEH caught exception 0x%08lX inside BotPartyTickCore", GetExceptionCode());
    }
    g_inTick = false;
}

static VOID CALLBACK OnMainThreadTimer(HWND, UINT, UINT_PTR, DWORD) {
    BotPartySafeTick();
}

extern "C" void __cdecl OnMainThreadPreDispatch() {
    if (g_uiThreadId == 0) {
        g_uiThreadId = GetCurrentThreadId();
    }
    if (GetCurrentThreadId() != g_uiThreadId) {
        return;
    }
    EnsureHandlerRegisteredOnUIThread();
    if (g_uiTimerId == 0) {
        g_uiTimerId = SetTimer(nullptr, 0, 100, &OnMainThreadTimer);
        DebugLog("Armed 100ms uiThread timer id=%llu on thread=%lu",
                 (unsigned long long)g_uiTimerId, g_uiThreadId);
    }
}

static __declspec(naked) void PreDispatchHookStub() {
    __asm {
        pushfd
        pushad
        call OnMainThreadPreDispatch
        popad
        popfd
        ret
    }
}

static __declspec(naked) void BotPartyFeatureGate() {
    __asm {
        cmp byte ptr [edi], 0
        jne forward_prev
        cmp word ptr [esp + 4], 7F31h
        jne forward_prev
        mov eax, 1
        ret 4
    forward_prev:
        jmp dword ptr [g_prevFeatureGate]
    }
}

static bool PatchJmp5(uintptr_t siteAddr, uintptr_t targetFn, size_t nopPadBytes = 0) {
    size_t total = 5 + nopPadBytes;
    auto* site = reinterpret_cast<uint8_t*>(siteAddr);
    if (!IsReadable(site, total)) {
        return false;
    }
    DWORD oldProt = 0;
    if (!VirtualProtect(site, total, PAGE_EXECUTE_READWRITE, &oldProt)) {
        return false;
    }
    intptr_t rel = static_cast<intptr_t>(targetFn) - static_cast<intptr_t>(siteAddr + 5);
    site[0] = 0xE9;
    *reinterpret_cast<int32_t*>(site + 1) = static_cast<int32_t>(rel);
    for (size_t i = 0; i < nopPadBytes; ++i) {
        site[5 + i] = 0x90;
    }
    DWORD dummy = 0;
    VirtualProtect(site, total, oldProt, &dummy);
    FlushInstructionCache(GetCurrentProcess(), site, total);
    return true;
}

static bool PatchRel32(uintptr_t siteAddr, uint8_t expectedOpcode, uintptr_t targetFn) {
    auto* site = reinterpret_cast<uint8_t*>(siteAddr);
    if (!IsReadable(site, 5) || site[0] != expectedOpcode) {
        return false;
    }
    DWORD oldProt = 0;
    if (!VirtualProtect(site, 5, PAGE_EXECUTE_READWRITE, &oldProt)) {
        return false;
    }
    intptr_t rel = static_cast<intptr_t>(targetFn) - static_cast<intptr_t>(siteAddr + 5);
    site[0] = expectedOpcode;
    *reinterpret_cast<int32_t*>(site + 1) = static_cast<int32_t>(rel);
    DWORD dummy = 0;
    VirtualProtect(site, 5, oldProt, &dummy);
    FlushInstructionCache(GetCurrentProcess(), site, 5);
    return true;
}

static void* BuildPrologueTrampoline(uint8_t* trampSlot, uintptr_t targetAddr, size_t stolenBytes, uintptr_t detourFn) {
    const auto* src = reinterpret_cast<const uint8_t*>(targetAddr);
    if (!trampSlot || stolenBytes < 5 || !IsReadable(src, stolenBytes)) {
        return nullptr;
    }
    memcpy(trampSlot, src, stolenBytes);
    uintptr_t jmpSite = reinterpret_cast<uintptr_t>(trampSlot + stolenBytes);
    uintptr_t resume  = targetAddr + stolenBytes;
    trampSlot[stolenBytes] = 0xE9;
    *reinterpret_cast<int32_t*>(trampSlot + stolenBytes + 1) =
        static_cast<int32_t>(static_cast<intptr_t>(resume) - static_cast<intptr_t>(jmpSite + 5));
    FlushInstructionCache(GetCurrentProcess(), trampSlot, stolenBytes + 5);

    if (!PatchJmp5(targetAddr, detourFn, stolenBytes - 5)) {
        return nullptr;
    }
    return trampSlot;
}

static void InitOptionalDebugConfig() {
    wchar_t dir[MAX_PATH] = {};
    DWORD n = GetModuleFileNameW(g_selfModule ? g_selfModule : GetModuleHandleW(nullptr), dir, MAX_PATH - 32);
    if (n == 0 || n >= MAX_PATH - 32) {
        return;
    }
    while (n > 0 && dir[n - 1] != L'\\' && dir[n - 1] != L'/') {
        --n;
    }
    dir[n] = L'\0';

    wchar_t iniPath[MAX_PATH] = {};
    wcscpy_s(iniPath, dir);
    wcscat_s(iniPath, L"BotPartyAI.ini");
    g_debugLogEnabled = GetPrivateProfileIntW(L"BotPartyAI", L"Debug", 0, iniPath) != 0;

    wcscpy_s(g_logFilePath, dir);
    wcscat_s(g_logFilePath, L"BotPartyAI.log");
}

static bool VerifyV221ClientAnchors() {
    HMODULE exe = GetModuleHandleW(nullptr);
    if (reinterpret_cast<uintptr_t>(exe) != kAddrExeImageBase) {
        return false;
    }
    if (!IsReadable(reinterpret_cast<const void*>(kAddrFeatureGate), 5) ||
        *reinterpret_cast<const uint8_t*>(kAddrFeatureGate) != 0xE9) {
        return false;
    }
    static const uint8_t kExpectedPreDispatch[8] = {0xE8, 0x23, 0xB7, 0x24, 0xFE, 0x83, 0xC4, 0x04};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrPacketPreDispatch), 8) ||
        memcmp(reinterpret_cast<const void*>(kAddrPacketPreDispatch), kExpectedPreDispatch, 8) != 0) {
        return false;
    }
    static const uint8_t kExpectedGetRole[5] = {0xA1, 0xB4, 0x6F, 0x7B, 0x05};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrGetRoleActor), 5) ||
        memcmp(reinterpret_cast<const void*>(kAddrGetRoleActor), kExpectedGetRole, 5) != 0) {
        return false;
    }
    static const uint8_t kExpectedGetName[7] = {0x8B, 0x81, 0x04, 0x04, 0x00, 0x00, 0xC3};
    static const uint8_t kExpectedSetName[9] = {0x55, 0x8B, 0xEC, 0x81, 0xC1, 0x04, 0x04, 0x00, 0x00};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrCharacGetName), 7) ||
        memcmp(reinterpret_cast<const void*>(kAddrCharacGetName), kExpectedGetName, 7) != 0 ||
        !IsReadable(reinterpret_cast<const void*>(kAddrCharacSetName), 9) ||
        memcmp(reinterpret_cast<const void*>(kAddrCharacSetName), kExpectedSetName, 9) != 0) {
        return false;
    }
    // CLstTable::Lookup (0x039047B0): 55 8B EC 83 EC 18
    static const uint8_t kExpectedLstLookup[6] = {0x55, 0x8B, 0xEC, 0x83, 0xEC, 0x18};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrLstTableLookup), 6) ||
        memcmp(reinterpret_cast<const void*>(kAddrLstTableLookup), kExpectedLstLookup, 6) != 0) {
        return false;
    }
    // ProcessPendingAPCSummons (0x02658880): 55 8B EC 83 EC 28
    static const uint8_t kExpectedPendingAPCs[6] = {0x55, 0x8B, 0xEC, 0x83, 0xEC, 0x28};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrProcessPendingAPCs), 6) ||
        memcmp(reinterpret_cast<const void*>(kAddrProcessPendingAPCs), kExpectedPendingAPCs, 6) != 0) {
        return false;
    }
    // CreatePlayerAPC (0x030C5F30): 55 8B EC 6A FF
    static const uint8_t kExpectedCreateAPC[5] = {0x55, 0x8B, 0xEC, 0x6A, 0xFF};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrCreatePlayerAPC), 5) ||
        memcmp(reinterpret_cast<const void*>(kAddrCreatePlayerAPC), kExpectedCreateAPC, 5) != 0) {
        return false;
    }
    // CUserCharac::InitAPCFromSpec (0x02765020): 55 8B EC 6A FF
    static const uint8_t kExpectedPlayerAPCInit[5] = {0x55, 0x8B, 0xEC, 0x6A, 0xFF};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrPlayerAPCInitFromSpec), 5) ||
        memcmp(reinterpret_cast<const void*>(kAddrPlayerAPCInitFromSpec), kExpectedPlayerAPCInit, 5) != 0) {
        return false;
    }
    // Overhead floating nameplate [actor+0xD98] assign inside InitAPCFromSpec (0x027658D7): E8 C4 A4 CF FD
    static const uint8_t kExpectedD98NameCall[5] = {0xE8, 0xC4, 0xA4, 0xCF, 0xFD};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrPlayerAPCNameCallSite), 5) ||
        memcmp(reinterpret_cast<const void*>(kAddrPlayerAPCNameCallSite), kExpectedD98NameCall, 5) != 0) {
        return false;
    }
    // ChatWindow::AddSystemMessage (0x02A00580): 55 8B EC 83 EC 48
    static const uint8_t kExpectedChatSys[6] = {0x55, 0x8B, 0xEC, 0x83, 0xEC, 0x48};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrChatSystemMessage), 6) ||
        memcmp(reinterpret_cast<const void*>(kAddrChatSystemMessage), kExpectedChatSys, 6) != 0) {
        return false;
    }
    if (!IsReadable(reinterpret_cast<const void*>(kAddrPartyGetLocalSlot), 5) ||
        *reinterpret_cast<const uint8_t*>(kAddrPartyGetLocalSlot) != 0x56 ||
        !IsReadable(reinterpret_cast<const void*>(kAddrGetLocalPartyRecord), 6) ||
        *reinterpret_cast<const uint8_t*>(kAddrGetLocalPartyRecord) != 0x8B ||
        !IsReadable(reinterpret_cast<const void*>(kAddrUDPSetSlotStatus), 5) ||
        *reinterpret_cast<const uint8_t*>(kAddrUDPSetSlotStatus) != 0xE9 ||
        !IsReadable(reinterpret_cast<const void*>(kAddrNotifyPeerConnectedUI), 5) ||
        *reinterpret_cast<const uint8_t*>(kAddrNotifyPeerConnectedUI) != 0xE9) {
        return false;
    }
    // CAvatarInventory::Clear (0x025F3F10): 55 8B EC 83 EC 14
    static const uint8_t kExpectedAvClear[6] = {0x55, 0x8B, 0xEC, 0x83, 0xEC, 0x14};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrAvatarInvClear), 6) ||
        memcmp(reinterpret_cast<const void*>(kAddrAvatarInvClear), kExpectedAvClear, 6) != 0) {
        return false;
    }
    // CAvatarInventory::EquipAvatar (0x025F04E0): 55 8B EC 6A FF
    static const uint8_t kExpectedAvEquip[5] = {0x55, 0x8B, 0xEC, 0x6A, 0xFF};
    if (!IsReadable(reinterpret_cast<const void*>(kAddrAvatarInvEquipSlot), 5) ||
        memcmp(reinterpret_cast<const void*>(kAddrAvatarInvEquipSlot), kExpectedAvEquip, 5) != 0) {
        return false;
    }
    return true;
}

} // namespace

extern "C" __declspec(dllexport) BOOL __cdecl ClientPatchPluginInit() {
    static bool s_initialized = false;
    if (s_initialized) {
        return TRUE;
    }
    s_initialized = true;

    InitOptionalDebugConfig();
    if (!VerifyV221ClientAnchors()) {
        DebugLog("VerifyV221ClientAnchors failed; BotPartyAI leaving process untouched.");
        return TRUE;
    }

    g_trampolinePage = reinterpret_cast<uint8_t*>(
        VirtualAlloc(nullptr, 256, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE));
    if (!g_trampolinePage) {
        DebugLog("VirtualAlloc for trampolines failed");
        return TRUE;
    }

    int32_t prevRel = *reinterpret_cast<const int32_t*>(kAddrFeatureGate + 1);
    g_prevFeatureGate = static_cast<uintptr_t>(
        static_cast<intptr_t>(kAddrFeatureGate + 5) + static_cast<intptr_t>(prevRel));

    if (!PatchRel32(kAddrFeatureGate, 0xE9, reinterpret_cast<uintptr_t>(&BotPartyFeatureGate))) {
        DebugLog("Failed to patch FeatureGate at 0x06EA8000");
        return TRUE;
    }
    if (!PatchRel32(kAddrPacketPreDispatch, 0xE8, reinterpret_cast<uintptr_t>(&PreDispatchHookStub))) {
        DebugLog("Failed to patch PacketPreDispatch at 0x0251E3A8");
        return TRUE;
    }

    g_origLstTableLookup = reinterpret_cast<LstTableLookupFn>(
        BuildPrologueTrampoline(
            g_trampolinePage + 0,
            kAddrLstTableLookup,
            6,
            reinterpret_cast<uintptr_t>(&HookedLstTableLookup)));
    if (!g_origLstTableLookup) {
        DebugLog("Failed to hook CLstTable::Lookup at 0x039047B0");
    }

    g_origProcessPendingAPCs = reinterpret_cast<ProcessPendingAPCsFn>(
        BuildPrologueTrampoline(
            g_trampolinePage + 32,
            kAddrProcessPendingAPCs,
            6,
            reinterpret_cast<uintptr_t>(&HookedProcessPendingAPCSummons)));
    if (!g_origProcessPendingAPCs) {
        DebugLog("Failed to hook ProcessPendingAPCSummons at 0x02658880");
    }

    g_origCreatePlayerAPC = reinterpret_cast<CreatePlayerAPCFn>(
        BuildPrologueTrampoline(
            g_trampolinePage + 64,
            kAddrCreatePlayerAPC,
            5,
            reinterpret_cast<uintptr_t>(&HookedCreatePlayerAPC)));
    if (!g_origCreatePlayerAPC) {
        DebugLog("Failed to hook CreatePlayerAPC at 0x030C5F30");
    }

    g_origPlayerAPCInitSpec = reinterpret_cast<PlayerAPCInitSpecFn>(
        BuildPrologueTrampoline(
            g_trampolinePage + 96,
            kAddrPlayerAPCInitFromSpec,
            5,
            reinterpret_cast<uintptr_t>(&HookedPlayerAPCInitFromSpec)));
    if (!g_origPlayerAPCInitSpec) {
        DebugLog("Failed to hook CUserCharac::InitAPCFromSpec at 0x02765020");
    }

    g_origChatSystemMessage = reinterpret_cast<ChatSystemMessageFn>(
        BuildPrologueTrampoline(
            g_trampolinePage + 128,
            kAddrChatSystemMessage,
            6,
            reinterpret_cast<uintptr_t>(&HookedChatSystemMessage)));
    if (!g_origChatSystemMessage) {
        DebugLog("Failed to hook ChatSystemMessage at 0x02A00580");
        g_origChatSystemMessage = reinterpret_cast<ChatSystemMessageFn>(kAddrChatSystemMessage);
    }

    if (!PatchRel32(kAddrPlayerAPCNameCallSite, 0xE8, reinterpret_cast<uintptr_t>(&HookedAssignPlayerAPCDisplayName))) {
        DebugLog("Failed to patch PlayerAPC [actor+0xD98] name call at 0x027658D7");
    }

    if (!PatchJmp5(kAddrCharacSetName, reinterpret_cast<uintptr_t>(&HookedCharacSetName))) {
        DebugLog("Failed to patch CCharac::SetName at 0x027F5EE0");
    }
    if (!PatchJmp5(kAddrCharacGetName, reinterpret_cast<uintptr_t>(&HookedCharacGetName))) {
        DebugLog("Failed to patch CCharac::GetName at 0x027F5ED0");
    }

    DebugLog("BotPartyAI v2.5 initialized cleanly (prevFeatureGate=0x%08X pendingTramp=%p createApcTramp=%p apcInitTramp=%p chatTramp=%p)",
             (unsigned)g_prevFeatureGate,
             reinterpret_cast<void*>(g_origProcessPendingAPCs),
             reinterpret_cast<void*>(g_origCreatePlayerAPC),
             reinterpret_cast<void*>(g_origPlayerAPCInitSpec),
             reinterpret_cast<void*>(g_origChatSystemMessage));
    return TRUE;
}

BOOL APIENTRY DllMain(HMODULE hModule, DWORD ul_reason_for_call, LPVOID) {
    if (ul_reason_for_call == DLL_PROCESS_ATTACH) {
        g_selfModule = hModule;
        DisableThreadLibraryCalls(hModule);
    }
    return TRUE;
}
