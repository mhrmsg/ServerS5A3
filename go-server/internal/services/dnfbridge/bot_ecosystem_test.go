package dnfbridge

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	dnfauction "longheng.io/server/internal/modules/dnf/auction"
	"longheng.io/server/internal/modules/dnf/channelcatalog"
	"longheng.io/server/internal/modules/dnf/channelinfo"
	dnfrepo "longheng.io/server/internal/modules/dnf/repository"
	dnfrepomemory "longheng.io/server/internal/modules/dnf/repository/memory"
	"longheng.io/server/internal/modules/dnf/worldmap"
)

func newTestBotCatalog(t *testing.T) *channelcatalog.Catalog {
	t.Helper()
	raw := []byte("[dungeon]\n`[elven_guard]` `艾尔文防线` 1 2\n[/dungeon]\n[server]\n1 1 `洛兰` 2 `[elven_guard]` 11 0 0\n[/server]\n")
	idx, err := channelinfo.Parse(raw)
	if err != nil {
		t.Fatalf("parse channelinfo: %v", err)
	}
	cat, err := channelcatalog.New(idx, channelcatalog.Options{ServerID: 1})
	if err != nil {
		t.Fatalf("build catalog: %v", err)
	}
	return cat
}

func TestBotEcosystemCharacterIDIsolation(t *testing.T) {
	ctx := context.Background()
	repos := dnfrepomemory.NewMemoryGroup()

	// Seed one human character (ID=3) and two high-band virtual bot characters (ID=45001, 45301).
	if err := repos.Character.Save(ctx, dnfrepo.CharacterRecord{
		CharacterID: "3",
		AccountID:   "human-account-1",
		Name:        "真人剑魂",
		Job:         "0",
		Level:       90,
	}); err != nil {
		t.Fatal(err)
	}
	if err := repos.Character.Save(ctx, dnfrepo.CharacterRecord{
		CharacterID: "45001",
		AccountID:   botPoolAccountID,
		Name:        "独舞花火",
		Job:         "0",
		Level:       90,
	}); err != nil {
		t.Fatal(err)
	}
	if err := repos.Character.Save(ctx, dnfrepo.CharacterRecord{
		CharacterID: "45301",
		AccountID:   botDisjointAccountID,
		Name:        "满级分解01号",
		Job:         "14",
		Level:       90,
	}); err != nil {
		t.Fatal(err)
	}

	nextID, err := repos.Character.NextNumericID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if nextID != 4 {
		t.Fatalf("NextNumericID=%d, want 4 (virtual bots in 45000+ band must never advance human IDs)", nextID)
	}
}

func TestBotEcosystemTownPresenceAndOfflineCloneEviction(t *testing.T) {
	t.Setenv(botEcosystemEnv, "on")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repos := dnfrepomemory.NewMemoryGroup()
	// Pre-create a real player account with an offline Lv.88 Seraphim character (ID=7).
	if err := repos.Character.Save(ctx, dnfrepo.CharacterRecord{
		CharacterID: "7",
		AccountID:   "player-acc-7",
		Name:        "我的小号奶妈",
		Job:         "14",
		Level:       88,
		Stats:       map[string]int64{"grow_type": 1, "exp": 1000},
	}); err != nil {
		t.Fatal(err)
	}

	svc := &Service{
		options:                options{gameUpperHeader: gameUpperHeaderChannel13, gameUpperBodyCodec: gameUpperBodyCodecPlain},
		repositoryProvider:     func() (dnfrepo.Group, bool) { return repos, true },
		onlinePlayers:          newOnlinePlayerManager(),
		catalog:                newTestBotCatalog(t),
		gameSessions:           make(map[uint16]*gameSession),
		auctionItemEligibility: func(uint32) bool { return true },
	}
	seedAuctionSequenceForBridge(t, svc, 500)

	svc.startBotEcosystem(ctx)
	defer svc.stopBotEcosystem()

	// Wait until bot ecosystem finishes initial seeding & mounting.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		rt := svc.activeBotEcosystem()
		if rt != nil {
			rt.mu.Lock()
			ready := rt.ready
			_, hasClone := rt.offlineClones[7]
			townCount := len(rt.townBots)
			rt.mu.Unlock()
			if ready && townCount > 0 && hasClone {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}

	rt := svc.activeBotEcosystem()
	if rt == nil {
		t.Fatal("bot ecosystem runtime not started")
	}
	rt.mu.Lock()
	townCount := len(rt.townBots)
	_, hasOfflineClone := rt.offlineClones[7]
	rt.mu.Unlock()
	if townCount == 0 {
		t.Fatal("expected town bots to be seeded and mounted")
	}
	if !hasOfflineClone {
		t.Fatal("expected offline real-player character 7 to be mounted in town as Adventure Squad clone")
	}
	if sess, ok := svc.onlineGameSession(7); !ok || sess == nil || !sess.isVirtualBot {
		t.Fatalf("expected virtual bot session for offline character 7, got ok=%t sess=%v", ok, sess)
	}
	if snap, err := svc.administrativeOnlineSnapshot(); err != nil || len(snap.Members) != 0 {
		t.Fatalf("expected administrativeOnlineSnapshot to exclude virtual bots, got err=%v members=%v", err, snap)
	}

	// Now simulate the real human owner logging in and binding character 7!
	ch := svc.catalog.Channels()[0]
	humanConn := &bufferConn{}
	humanSess := &gameSession{
		conn:                humanConn,
		connID:              "human-conn-7",
		accountID:           "player-acc-7",
		channel:             ch,
		residentChannel:     ch,
		selectedCharacterID: 0,
	}
	svc.bindGameSessionCharacter(humanSess, 7)

	boundSess, ok := svc.onlineGameSession(7)
	if !ok || boundSess != humanSess || boundSess.isVirtualBot {
		t.Fatalf("human login failed to evict offline clone: ok=%t boundSess=%p want=%p", ok, boundSess, humanSess)
	}
	if snap, err := svc.administrativeOnlineSnapshot(); err != nil || len(snap.Members) != 1 || snap.Members[0].CharacterID != 7 {
		t.Fatalf("expected administrativeOnlineSnapshot to report real human character 7, got err=%v members=%v", err, snap)
	}
}

func TestBotEcosystemSmartAuctionSupplyRecycleAndFlashSale(t *testing.T) {
	t.Setenv(botEcosystemEnv, "on")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repos := dnfrepomemory.NewMemoryGroup()
	// Seed a real player seller (ID=12) with 50 Magtonium (3341) listed at a reasonable price (3500 gold/unit).
	seedCurrentAuctionBridgeCharacter(t, ctx, repos, "12", "human-seller-12", "搬砖剑圣", 100_000, map[string]dnfrepo.ItemStack{
		"0:5": {ItemID: 3341, Count: 50, RawEntry: make([]byte, currentItemListEntryWireSize)},
	})

	svc := &Service{
		options:                options{gameUpperHeader: gameUpperHeaderChannel13, gameUpperBodyCodec: gameUpperBodyCodecPlain},
		repositoryProvider:     func() (dnfrepo.Group, bool) { return repos, true },
		onlinePlayers:          newOnlinePlayerManager(),
		catalog:                newTestBotCatalog(t),
		gameSessions:           make(map[uint16]*gameSession),
		auctionItemEligibility: func(uint32) bool { return true },
	}
	seedAuctionSequenceForBridge(t, svc, 1000)

	// Player registers 50 Magtonium (3341) at 3,500 gold each (total 175,000 gold).
	owner, err := svc.currentAuctionOwner()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.EnsureEscrow(ctx); err != nil {
		t.Fatal(err)
	}
	lid, err := owner.AllocateListingID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = owner.Register(ctx, dnfauction.RegisterCommand{
		ListingID:    lid,
		SellerID:     "12",
		AccountID:    "human-seller-12",
		SellerName:   "搬砖剑圣",
		ListType:     0,
		SourceSlot:   5,
		ExpectedID:   3341,
		Count:        50,
		UnitPrice:    3500,
		StartPrice:   -1,
		BuyoutPrice:  3500,
		Deposit:      dnfauction.ListingDepositGold,
		FeePercent:   dnfauction.SaleFeePercent,
		Duration:     24 * time.Hour,
		ListingLimit: 10,
	})
	if err != nil {
		t.Fatalf("register player listing: %v", err)
	}

	svc.startBotEcosystem(ctx)
	defer svc.stopBotEcosystem()

	// Wait for initial tickMarketSupplyAndRecycle to stock bot listings AND buy out player listing lid!
	deadline := time.Now().Add(5 * time.Second)
	playerPaid := false
	botSupplyCount := 0
	for time.Now().Before(deadline) {
		box, found, _ := repos.Mailbox.Load(ctx, "12")
		if found && len(box.Mails) > 0 {
			for _, m := range box.Mails {
				if m.Gold > 0 {
					playerPaid = true
				}
			}
		}
		listings, _ := owner.Search(ctx, nil)
		botSupplyCount = len(listings)
		if playerPaid && botSupplyCount >= 10 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !playerPaid {
		t.Fatal("expected bot auction_recycle to buy out player listing and settle gold via official system mail")
	}
	if botSupplyCount < 10 {
		t.Fatalf("expected bot fake_market supply >= 10 listings, got %d", botSupplyCount)
	}

	// Trigger Quitting Flash Sale ("退坑1折甩卖") and verify flash listings are posted!
	rt := svc.activeBotEcosystem()
	posted := rt.triggerQuittingFlashSaleEvent()
	if posted == 0 {
		t.Fatal("expected triggerQuittingFlashSaleEvent to post discounted flash-sale listings")
	}
}

func TestBotEcosystemSocialMemoryLLMAndSlashCommands(t *testing.T) {
	// Spin up a local mock OpenAI/DeepSeek-compatible LLM endpoint verifying JSON memory contract.
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"content": `{"text":"记得你呀老哥！等刷完这把时间广场咱俩去卢克！","memory":"玩家喜欢刷时间广场和卢克"}`,
					},
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer llmSrv.Close()

	t.Setenv(botEcosystemEnv, "on")
	t.Setenv(botSocialAPIURLEnv, llmSrv.URL)
	t.Setenv(botSocialAPIKeyEnv, "test-local-key")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repos := dnfrepomemory.NewMemoryGroup()
	seedCurrentAuctionBridgeCharacter(t, ctx, repos, "15", "human-acc-15", "剑神玩家", 500_000, nil)
	// Also seed an inactive Lv.50 alt character (ID=16) on the same account for Adventure Squad sync!
	seedCurrentAuctionBridgeCharacter(t, ctx, repos, "16", "human-acc-15", "冒险团小奶妈", 50_000, nil)

	svc := &Service{
		options:                options{gameUpperHeader: gameUpperHeaderChannel13, gameUpperBodyCodec: gameUpperBodyCodecPlain},
		repositoryProvider:     func() (dnfrepo.Group, bool) { return repos, true },
		onlinePlayers:          newOnlinePlayerManager(),
		catalog:                newTestBotCatalog(t),
		gameSessions:           make(map[uint16]*gameSession),
		auctionItemEligibility: func(uint32) bool { return true },
	}
	seedAuctionSequenceForBridge(t, svc, 2000)
	svc.startBotEcosystem(ctx)
	defer svc.stopBotEcosystem()

	deadline := time.Now().Add(5 * time.Second)
	var rt *botEcosystemRuntime
	for time.Now().Before(deadline) {
		rt = svc.activeBotEcosystem()
		if rt != nil {
			rt.mu.Lock()
			ok := rt.ready
			rt.mu.Unlock()
			if ok {
				break
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if rt == nil {
		t.Fatal("bot runtime not ready")
	}

	var sampleBot *botManagedActor
	rt.mu.Lock()
	for _, b := range rt.townBots {
		sampleBot = b
		break
	}
	rt.mu.Unlock()
	if sampleBot == nil {
		t.Fatal("no sample bot available")
	}

	// 1. Test BotSocial LLM reply + memory persistence
	reply := rt.generateBotSocialReply(15, "剑神玩家", sampleBot, "一起刷卢克吗？", false)
	if !strings.Contains(reply, "时间广场") {
		t.Fatalf("unexpected LLM social reply: %q", reply)
	}
	rt.mu.Lock()
	mem := rt.socialMemory["15->"+strconv.Itoa(int(sampleBot.CharID))]
	rt.mu.Unlock()
	if mem == nil || !strings.Contains(mem.Summary, "卢克") {
		t.Fatalf("expected long-term memory summary to persist, got %+v", mem)
	}

	// 2. Test /助战 slash command mailing Companion Contract Pack
	conn := &bufferConn{}
	playerSess := &gameSession{
		conn:                conn,
		connID:              "human-15",
		accountID:           "human-acc-15",
		selectedCharacterID: 15,
	}
	ch15, _, _ := repos.Character.Load(ctx, "15")
	ch15.Level = 90
	_ = repos.Character.Save(ctx, ch15)
	handled, err := svc.tryHandleBotSlashCommand(playerSess, 17, ch15, 0, encodeBotChatGB18030("/助战", 64))
	if err != nil || !handled {
		t.Fatalf("slash command /助战 failed: handled=%t err=%v", handled, err)
	}
	box15, found, _ := repos.Mailbox.Load(ctx, "15")
	if !found || len(box15.Mails) < 2 {
		t.Fatalf("expected /助战 to deliver companion contract mails, got found=%t count=%d", found, len(box15.Mails))
	}

	// 3. Test 90JP Adventure Squad Alt EXP Sync + Forced Dungeon Intrusion + PvP Elo Sparring!
	t.Setenv(botIntrusionRateBpsEnv, "10000")
	svc.onBotDungeonCleared(playerSess, 101, ch15, 100_000)
	svc.onBotPVPPracticeCompleted(&currentPVPMember{session: playerSess, characterID: 15})

	// Wait briefly for async reward workers
	deadline = time.Now().Add(3 * time.Second)
	altExpSynced := false
	intrusionMailed := false
	for time.Now().Before(deadline) {
		alt16, ok16, _ := repos.Character.Load(ctx, "16")
		if ok16 && alt16.Stats["exp"] >= 35_000 {
			altExpSynced = true
		}
		b15, okB, _ := repos.Mailbox.Load(ctx, "15")
		if okB {
			for _, m := range b15.Mails {
				if strings.Contains(m.Title, "强敌乱入") {
					intrusionMailed = true
				}
			}
		}
		if altExpSynced && intrusionMailed {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !altExpSynced {
		alt16, _, _ := repos.Character.Load(ctx, "16")
		t.Fatalf("expected alt character 16 to gain 35%% Adventure Squad shared EXP, got stats=%v", alt16.Stats)
	}
	if !intrusionMailed {
		t.Fatal("expected forced 90JP Dungeon Intrusion to deliver Challenger victory loot mail")
	}
	if prefs := rt.prefsForPlayer(15); prefs.PVPRating <= 1000 || prefs.PVPWins != 1 {
		t.Fatalf("expected PvP Elo rating > 1000 and wins=1, got %+v", prefs)
	}
}

func TestBotEcosystemReal90CNPVFSmoke(t *testing.T) {
	const realPVF = `D:\DNF90CN_阿拉德90怀旧服\Script.pvf`
	if _, err := http.Dir(`D:\DNF90CN_阿拉德90怀旧服`).Open("Script.pvf"); err != nil {
		t.Skip("local 90CN Script.pvf not present; skipping real-PVF bot smoke check")
	}

	t.Setenv(botEcosystemEnv, "on")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	repos := dnfrepomemory.NewMemoryGroup()
	svc := &Service{
		options: options{
			pvfPath:            realPVF,
			gameUpperHeader:    gameUpperHeaderChannel13,
			gameUpperBodyCodec: gameUpperBodyCodecPlain,
		},
		repositoryProvider: func() (dnfrepo.Group, bool) { return repos, true },
		onlinePlayers:      newOnlinePlayerManager(),
		catalog:            newTestBotCatalog(t),
		gameSessions:       make(map[uint16]*gameSession),
	}
	if err := svc.preloadPVFItemCatalog(ctx); err != nil {
		t.Fatalf("preloadPVFItemCatalog: %v", err)
	}
	if err := svc.preloadExpertJobCatalog(ctx); err != nil {
		t.Fatalf("preloadExpertJobCatalog: %v", err)
	}
	if err := svc.preloadTownCatalog(ctx); err != nil {
		t.Fatalf("preloadTownCatalog: %v", err)
	}
	seedAuctionSequenceForBridge(t, svc, 3000)

	svc.startBotEcosystem(ctx)
	defer svc.stopBotEcosystem()

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if rt := svc.activeBotEcosystem(); rt != nil {
			rt.mu.Lock()
			ok := rt.ready
			rt.mu.Unlock()
			if ok {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}

	rt := svc.activeBotEcosystem()
	if rt == nil {
		t.Fatal("bot ecosystem not started with real PVF")
	}
	rt.mu.Lock()
	ready := rt.ready
	wardrobe := rt.cachedWardrobe
	disjointCnt := len(rt.disjointBots)
	rt.mu.Unlock()
	if !ready {
		t.Fatal("bot ecosystem failed to become ready within 20s against real 90CN Script.pvf")
	}
	if len(wardrobe[0].Weapons) == 0 {
		t.Fatal("expected Swordman Lv.80-90 Epic Weapons with model layers resolved from real 90CN Script.pvf")
	}
	if disjointCnt == 0 {
		t.Fatal("expected public Lv.11 Disassembler bots with PVF-validated store coordinates")
	}
	svc.expertJobStoreMu.Lock()
	liveStores := len(svc.expertJobStores)
	svc.expertJobStoreMu.Unlock()
	if liveStores == 0 {
		t.Fatal("expected live NOTI538 public Lv.11 Disassembler stores registered in expertJobStores")
	}
	for _, spec := range bot90CNMarketCatalog {
		if !svc.currentAuctionItemEligible(spec.ItemID) {
			t.Fatalf("market catalog item %d (%s) is not auction-eligible in real 90CN Script.pvf", spec.ItemID, spec.Name)
		}
	}
}

func TestBotEcosystemVirtualPartyJoinStashSpawnAndTownReturn(t *testing.T) {
	s, human, bot, srcConn, _ := ordinaryPeerSessions(t)
	// Turn peer `bot` into a conn==nil virtual town bot, mirroring bot_ecosystem_town.go!
	bot.isVirtualBot = true
	bot.conn = nil
	bot.launcherCharacterName = "星辰无悔"

	// Attach a live botEcosystemRuntime holding this town bot so stash/spawn/rejoin work end-to-end.
	rt := &botEcosystemRuntime{
		service:                s,
		townBots:               make(map[uint16]*botManagedActor),
		disjointBots:           make(map[uint16]*botManagedActor),
		offlineClones:          make(map[uint16]*botManagedActor),
		stashedPartyCompanions: make(map[uint16]*botStashedPartyGroup),
	}
	rt.townBots[bot.selectedCharacterID] = &botManagedActor{
		CharID:    bot.selectedCharacterID,
		AccountID: botPoolAccountID,
		Name:      "星辰无悔",
		Job:       0, // 男鬼剑士 -> 索德罗斯 (10015717 / 1303)
		GrowType:  1,
		Level:     90,
		TownID:    39,
		AreaID:    0,
		ChannelID: human.channel.ID,
		PosX:      420,
		PosY:      240,
		Direction: 5,
		Session:   bot,
	}
	s.botEcosystem = rt
	defer func() { s.botEcosystem = nil }()

	// 1. Direct write to virtual bot via withGameWire must return nil (never "dnf game connection is unavailable").
	if err := s.sendGameUpperRawClassCodec(bot, 0x0007, []byte{1, 2, 3}, 0, true); err != nil {
		t.Fatalf("write to virtual bot returned error: %v", err)
	}

	// 2. Ordinary party invite (mode 0) to virtual town bot must ACK [1] and then ACCEPT into RuntimePartyManager!
	inviteBody := requestPeerPartyInviteBody(bot.selectedCharacterID)
	inviteBody[2] = 0
	ordinaryPeerCommand(t, s, human, 10, inviteBody)
	expectOnlyPeerFrame(t, srcConn, 1, 10, []byte{1})

	m := s.runtimePartyManagerForService()
	if m == nil {
		t.Fatal("expected RuntimePartyManager")
	}
	deadline := time.Now().Add(800 * time.Millisecond)
	joined := false
	for time.Now().Before(deadline) {
		if snap, ok := m.SnapshotByUser(human.selectedCharacterID, 0); ok && len(snap.Members) == 2 {
			if snap.Leader == human.selectedCharacterID {
				joined = true
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !joined {
		t.Fatal("expected virtual bot 星辰无悔 to accept party invite and join RuntimePartyManager")
	}
	if srcConn.write.Len() == 0 {
		t.Fatal("expected party join projection frames (op8/op11/op153/op9) to be written to human leader")
	}

	// Seed real weapon + avatars on `bot` in repository so we verify real player equipment & avatars are packed into BPA1 v2!
	repos := dnfrepomemory.NewMemoryGroup()
	s.repositoryProvider = func() (dnfrepo.Group, bool) { return repos, true }
	botIDStr := strconv.Itoa(int(bot.selectedCharacterID))
	_ = repos.Character.Save(context.Background(), dnfrepo.CharacterRecord{
		CharacterID: botIDStr,
		AccountID:   botPoolAccountID,
		Name:        "星辰无悔",
		Job:         "0",
		Level:       90,
		Stats:       map[string]int64{"grow_type": 3}, // 帝血弑天 (狂战士 GrowType=3 -> 1211)
	})
	_ = repos.Equipment.Save(context.Background(), dnfrepo.EquipmentRecord{
		CharacterID: botIDStr,
		Entries: map[string]dnfrepo.EquipmentEntry{
			"weapon": {
				SlotIndex: 12,
				ItemID:    110700319, // 荒古遗尘太刀
				Extra:     map[string]string{"current_exe_appearance_slot": "12"},
			},
			"avatar_0": buildBotAvatarEquipmentEntry(0, 80001001),
			"avatar_4": buildBotAvatarEquipmentEntry(4, 80001005),
		},
	})

	// 3. Preparing dungeon entry on `select_dungeon_op16` silently detaches virtual bot from server-side
	// RuntimePartyManager WITHOUT sending op9/op153 party-leave frames to client before CStageLoading!
	srcConn.write.Reset()
	s.prepareBotCompanionsForDungeonSelect(human, true, "select_dungeon_op16")
	if snap, ok := m.SnapshotByUser(human.selectedCharacterID, 0); ok && len(snap.Members) > 1 {
		t.Fatalf("expected virtual bot to be detached from server RuntimePartyManager during dungeon entry, still got %+v", snap)
	}
	if srcConn.write.Len() != 0 {
		t.Fatalf("expected 0 premature party-leave bytes sent before CStageLoading so 4-player loading cards appear, got %d bytes", srcConn.write.Len())
	}

	// 4. Simulate Room 1 FinishLoading: verify 30-min puppetLease is armed AND 512-byte class0 0x7f31 BPA1 v2 packet is emitted!
	srcConn.write.Reset()
	human.dungeon.mu.Lock()
	human.dungeon.runtime = &runtimeDungeonState{
		Character: dnfrepo.CharacterRecord{CharacterID: strconv.Itoa(int(human.selectedCharacterID))},
		Dungeon:   worldmap.Dungeon{ID: 42},
	}
	human.dungeon.mu.Unlock()

	s.onDungeonFinishLoadingBotCompanions(human)

	if !s.hasActiveCurrentDungeonPuppetLease(human, human.dungeon.runtime) {
		t.Fatal("expected 30-minute currentDungeonPuppetLease to be pre-armed on dungeon FinishLoading")
	}

	wireOut := srcConn.write.Bytes()
	if len(wireOut) < 13+botPartyCompanionPacketBytes {
		t.Fatalf("expected 0x7f31 BPA1 v2 packet (>=%d bytes), got %d bytes", 13+botPartyCompanionPacketBytes, len(wireOut))
	}
	// Locate "BPA1" magic (0x31415042 LE = 'B','P','A','1') inside outgoing stream
	bpaIdx := -1
	for i := 0; i+botPartyCompanionPacketBytes <= len(wireOut); i++ {
		if binary.LittleEndian.Uint32(wireOut[i:i+4]) == botPartyCompanionWireMagic {
			bpaIdx = i
			break
		}
	}
	if bpaIdx < 0 {
		t.Fatal("failed to find BPA1 magic in outgoing 0x7f31 wire frame")
	}
	bpa := wireOut[bpaIdx : bpaIdx+botPartyCompanionPacketBytes]
	if ver := binary.LittleEndian.Uint16(bpa[4:6]); ver != botPartyCompanionWireVersion {
		t.Fatalf("unexpected BPA1 version=%d, want %d", ver, botPartyCompanionWireVersion)
	}
	if bpa[6] != botPartyCompanionActionSpawn || bpa[7] != 1 {
		t.Fatalf("unexpected BPA1 header action=%d count=%d, want action=1 count=1", bpa[6], bpa[7])
	}
	if gotDungeon := binary.LittleEndian.Uint32(bpa[12:16]); gotDungeon != 42 {
		t.Fatalf("unexpected BPA1 dungeonID=%d, want 42", gotDungeon)
	}
	off := 16
	puppetItem := binary.LittleEndian.Uint32(bpa[off+0 : off+4])
	carrierAPC := binary.LittleEndian.Uint32(bpa[off+4 : off+8])
	targetAPC := binary.LittleEndian.Uint32(bpa[off+8 : off+12])
	if puppetItem != 2749028 || carrierAPC != 424 || targetAPC != 1211 {
		t.Fatalf("unexpected Berserker player-class spec carrier=%d/%d target=%d, want 2749028/424 -> 1211 ([勇士]狂战士)", puppetItem, carrierAPC, targetAPC)
	}
	// Verify Room 2 / Room 3 FinishLoading within the same RunGeneration does NOT re-dispatch a 2nd BPA1 Spawn wave!
	srcConn.write.Reset()
	s.onDungeonFinishLoadingBotCompanions(human)
	if srcConn.write.Len() != 0 {
		t.Fatalf("expected Room 2 FinishLoading to send 0 duplicate BPA1 bytes, got %d bytes", srcConn.write.Len())
	}
	if gotLv, gotJob, gotGrow, gotAvCnt := bpa[off+14], bpa[off+15], bpa[off+16], bpa[off+17]; gotLv != 90 || gotJob != 0 || gotGrow != 3 || gotAvCnt != 2 {
		t.Fatalf("unexpected companion metadata lv=%d job=%d grow=%d avCnt=%d, want 90/0/3/2", gotLv, gotJob, gotGrow, gotAvCnt)
	}
	if gotWeapon := binary.LittleEndian.Uint32(bpa[off+20 : off+24]); gotWeapon != 110700319 {
		t.Fatalf("unexpected weaponItemID=%d, want 110700319", gotWeapon)
	}
	if av0, av1 := binary.LittleEndian.Uint32(bpa[off+24:off+28]), binary.LittleEndian.Uint32(bpa[off+28:off+32]); av0 != 80001001 || av1 != 80001005 {
		t.Fatalf("unexpected avatarItemIDs=[%d, %d], want [80001001, 80001005]", av0, av1)
	}
	var nameUnits []uint16
	for j := 0; j < 32; j++ {
		u := binary.LittleEndian.Uint16(bpa[off+72+j*2 : off+74+j*2])
		if u == 0 {
			break
		}
		nameUnits = append(nameUnits, u)
	}
	if gotName := string(utf16.Decode(nameUnits)); gotName != "星辰无悔" {
		t.Fatalf("unexpected UTF-16LE companion name %q, want 星辰无悔", gotName)
	}

	// 5. Simulate returning to town: clear dungeon runtime and call restorePartyBotsOnTownReturn -> bot automatically rejoins!
	human.dungeon.mu.Lock()
	human.dungeon.runtime = nil
	human.dungeon.mu.Unlock()
	human.enterSelectDungeonSent = false
	srcConn.write.Reset()

	s.restorePartyBotsOnTownReturn(human)

	snapRestored, okRestored := m.SnapshotByUser(human.selectedCharacterID, 0)
	if !okRestored || len(snapRestored.Members) != 2 || snapRestored.Leader != human.selectedCharacterID {
		t.Fatalf("expected virtual bot 星辰无悔 to automatically rejoin party on town return, got ok=%t snap=%+v", okRestored, snapRestored)
	}

	// 6. Dismiss via `/退队` helper -> cleanly returns human to solo!
	if dismissed := rt.dismissBotsFromPlayerParty(human); dismissed != 1 {
		t.Fatalf("expected dismissBotsFromPlayerParty=1, got %d", dismissed)
	}
	if snapSolo, okSolo := m.SnapshotByUser(human.selectedCharacterID, 0); okSolo && len(snapSolo.Members) > 1 {
		t.Fatalf("expected solo after dismissBotsFromPlayerParty, got %+v", snapSolo)
	}
}
