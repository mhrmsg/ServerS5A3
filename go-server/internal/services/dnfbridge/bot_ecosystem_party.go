package dnfbridge

import (
	"context"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"longheng.io/server/internal/modules/dnf/alignedcmd"
	"longheng.io/server/internal/modules/dnf/party"
	dnfproto "longheng.io/server/internal/modules/dnf/protocol"
)

// bot_ecosystem_party.go implements Option B (90CN V221 Native Bot Party + In-Dungeon AI Companion):
//  1. Town Real Party Join: right-clicking a town bot ("邀请组队") or typing `/组队` joins 1~3
//     virtual bots into RuntimePartyManager with full native Party HUD (op8/op11/op153/op9),
//     immersive Party Chat dialogue, and cross-area town following.
//  2. Zero-Deadlock Dungeon Transition: when the human leader opens the dungeon selector (op15)
//     or selects a dungeon (op16), virtual bots (`isVirtualBot == true`, `conn == nil`) are
//     transparently stashed into `rt.stashedPartyCompanions[leaderCharID]` so solo+bots loads
//     instantaneously as 1 P2P peer and 2-humans+bots loads instantaneously via 2-human UDP relay.
//  3. Client Plugin Trigger (`class0 0x7f31`, 256-byte `BPA1` frame) + Server Kill-Ledger Lease:
//     on Room 1 `FinishLoading`, pre-arms a 30-minute `currentDungeonPuppetLease` on both
//     `session` and `dungeonPartyInstance` (authorizing 100% of `0x111` APC & `0x211` summon
//     monster/boss kills) and emits `0x7f31` so `BotPartyAI.dll` spawns the class-matched AI
//     teammates automatically and sets their floating character names to the exact bot names.
//  4. Seamless Return-to-Town Rejoin: when returning to town from a dungeon (or pressing ESC
//     on the dungeon selector), relocates the stashed bots beside the human leader and
//     automatically re-joins them into `RuntimePartyManager`.

const (
	botPartyCompanionTriggerOpcode uint16 = 0x7f31
	botPartyCompanionWireMagic     uint32 = 0x31415042 // "BPA1" little-endian
	botPartyCompanionWireVersion   uint16 = 2
	botPartyCompanionPacketBytes   int    = 512
	botPartyCompanionEntryBytes    int    = 160
	botPartyCompanionActionSpawn   byte   = 1
	botPartyCompanionActionClear   byte   = 2
	botPartyCompanionActionSyncUID byte   = 3
	botPartyMaxCompanions          int    = 3
	botPartyMaxAvatarSlots         int    = 12
)

type botPuppetTemplate struct {
	ItemID  uint32
	APCCode uint32
	MinLv   int
}

// Three distinct permanent `minLv=1, dur=900000ms (15m), exp=false, contract=false` `[summon apc]`
// carrier items in V221 Script.pvf. `BotPartyAI.dll` hooks `CLstTable::Lookup` (0x039047B0) on
// `AICharacterLst` (0x06744958) and redirects `CarrierAPCCode -> TargetAPCCode`, allowing ANY
// `(Job 0..14, GrowType 1..5)` official player-class `.aic` template to spawn with zero contract/expiry restriction.
var botCarrierPuppets = [botPartyMaxCompanions]botPuppetTemplate{
	{ItemID: 2749028, APCCode: 424, MinLv: 1},   // 诺伊尔本 (carrier 0)
	{ItemID: 2749025, APCCode: 5311, MinLv: 1},  // 比尔马克的变异少女 (carrier 1)
	{ItemID: 2749027, APCCode: 25301, MinLv: 1}, // 遗迹少女 (carrier 2)
}

// Official V221 `aicharacter/pvp/` Lv.86 `[勇士] / [冒险] / [普通]` player-class AI templates
// verified directly against `D:\DNF90CN_阿拉德90怀旧服\Script.pvf` for all 13 playable base jobs
// (`0..8, 11, 12, 13, 14`) and every valid subclass (`GrowType 1..5`).
// Using real player-class `.aic` templates (rather than story hero NPCs) ensures each grouped
// player enters the dungeon with their exact base character model, subclass skill kit, weapon, and avatars.
var botPlayerClassAPCPools = map[[2]byte][3]uint32{
	// 0: 男鬼剑士 (1=剑魂, 2=鬼泣, 3=狂战士, 4=阿修罗)
	{0, 1}: {1209, 1205, 1201},
	{0, 2}: {1210, 1206, 1202},
	{0, 3}: {1211, 1207, 1203},
	{0, 4}: {1212, 1208, 1204},
	// 1: 女格斗家 (1=气功师, 2=散打, 3=街霸, 4=柔道家)
	{1, 1}: {6208, 6204, 6200},
	{1, 2}: {6209, 6205, 6201},
	{1, 3}: {6210, 6206, 6202},
	{1, 4}: {6211, 6207, 6203},
	// 2: 男神枪手 (1=漫游枪手, 2=枪炮师, 3=机械师, 4=弹药专家)
	{2, 1}: {11209, 11205, 11201},
	{2, 2}: {11210, 11206, 11202},
	{2, 3}: {11211, 11207, 11203},
	{2, 4}: {11212, 11208, 11204},
	// 3: 女魔法师 (1=元素师, 2=召唤师, 3=战斗法师, 4=魔道学者)
	{3, 1}: {15129, 15125, 15121},
	{3, 2}: {15130, 15126, 15122},
	{3, 3}: {15131, 15127, 15123},
	{3, 4}: {15132, 15128, 15124},
	// 4: 男圣职者 (1=圣骑士, 2=蓝拳圣使, 3=驱魔师, 4=复仇者)
	{4, 1}: {21209, 21205, 21201},
	{4, 2}: {21210, 21206, 21202},
	{4, 3}: {21211, 21207, 21203},
	{4, 4}: {21212, 21208, 21204},
	// 5: 女神枪手 (1=漫游枪手, 2=枪炮师, 3=机械师, 4=弹药专家)
	{5, 1}: {26209, 26205, 26201},
	{5, 2}: {26210, 26206, 26202},
	{5, 3}: {26211, 26207, 26203},
	{5, 4}: {26212, 26208, 26204},
	// 6: 暗夜使者 (1=刺客, 2=死灵术士, 3=忍者, 4=影舞者)
	{6, 1}: {31208, 31204, 31200},
	{6, 2}: {31209, 31205, 31201},
	{6, 3}: {31210, 31206, 31202},
	{6, 4}: {31211, 31207, 31203},
	// 7: 男格斗家 (1=气功师, 2=散打, 3=街霸, 4=柔道家)
	{7, 1}: {36208, 36204, 36200},
	{7, 2}: {36209, 36205, 36201},
	{7, 3}: {36210, 36206, 36202},
	{7, 4}: {36211, 36207, 36203},
	// 8: 男魔法师 (1=元素爆破师, 2=冰结师, 3=血法师, 4=逐风者, 5=次元行者)
	{8, 1}: {41205, 41203, 41201},
	{8, 2}: {41206, 41204, 41202},
	{8, 3}: {41212, 41211, 41210},
	{8, 4}: {41215, 41214, 41213},
	{8, 5}: {41218, 41217, 41216},
	// 11: 女鬼剑士 (1=驭剑士/剑皇, 2=暗殿骑士/暗帝, 3=契魔者/剑魔, 4=流浪武士/剑豪)
	{11, 1}: {56208, 56204, 56200},
	{11, 2}: {56209, 56205, 56201},
	{11, 3}: {56210, 56206, 56202},
	{11, 4}: {56211, 56207, 56203},
	// 12: 守护者 (1=精灵骑士, 2=混沌魔灵, 3=帕拉丁, 4=龙骑士)
	{12, 1}: {61202, 61201, 61200},
	{12, 2}: {61211, 61210, 61209},
	{12, 3}: {61203, 61205, 61204},
	{12, 4}: {61206, 61208, 61207},
	// 13: 魔枪士 (1=征战者/圣武枪魂, 2=决战者)
	{13, 1}: {65125, 65123, 65121},
	{13, 2}: {65126, 65124, 65122},
	// 14: 女圣职者 (1=圣骑士/炽天使, 2=异端审判者, 3=巫女/神龙天女, 4=诱魔者)
	{14, 1}: {71202, 71201, 71200},
	{14, 2}: {71205, 71204, 71203},
	{14, 3}: {71208, 71207, 71206},
	{14, 4}: {71211, 71210, 71209},
}

type botPartyCompanionSpec struct {
	BotCharID      uint16
	Name           string
	Job            byte
	GrowType       byte
	Level          byte
	PuppetItemID   uint32
	CarrierAPCCode uint32
	TargetAPCCode  uint32
	WeaponItemID   uint32
	AvatarItemIDs  []uint32
}

type botStashedPartyGroup struct {
	LeaderCharID          uint16
	RunGeneration         uint32
	DispatchedRunGen      uint32
	Companions            []botPartyCompanionSpec
	DeferClientPartyClear bool
	StashedAt             time.Time
}

var botPartyJoinGreetings = []string{
	"来啦队长！随时准备进图开刷，全程火力拉满~",
	"收到邀请！进图我自动跟上配合，走起！",
	"算我一个！正好疲劳还没刷完，咱们冲！",
	"进队啦~ 队长尽管开图，小怪Boss包在我身上！",
}

var botPartyReturnGreetings = []string{
	"爽！刚才那把配合真丝滑，队长还继续刷吗？",
	"回来啦~ 装备分解修一修，随时准备下一把！",
	"这效率绝了！要继续刷直接走传送门就行~",
}

func resolveBotCompanionPlayerClassAPC(slotIdx int, job byte, rawGrow byte, usedTargetAPC map[uint32]bool) (uint32, uint32, uint32, byte) {
	if slotIdx < 0 {
		slotIdx = 0
	}
	carrier := botCarrierPuppets[slotIdx%len(botCarrierPuppets)]
	normGrow := rawGrow & 0x0F
	if normGrow == 0 {
		normGrow = 1
	}
	pool, ok := botPlayerClassAPCPools[[2]byte{job, normGrow}]
	if !ok {
		normGrow = 1
		pool, ok = botPlayerClassAPCPools[[2]byte{job, 1}]
	}
	if !ok {
		pool = botPlayerClassAPCPools[[2]byte{0, 1}]
	}
	for _, cand := range pool {
		if cand != 0 && !usedTargetAPC[cand] {
			usedTargetAPC[cand] = true
			return carrier.ItemID, carrier.APCCode, cand, normGrow
		}
	}
	return carrier.ItemID, carrier.APCCode, pool[0], normGrow
}

func (s *Service) loadGroupedPlayerCombatSpec(
	ctx context.Context,
	slotIdx int,
	charID uint16,
	refLevel int,
	fallbackActor *botManagedActor,
	usedTargetAPC map[uint32]bool,
) botPartyCompanionSpec {
	name := "阿拉德冒险家"
	job := byte(0)
	grow := byte(1)
	lv := byte(max(1, min(90, refLevel)))
	var weaponItemID uint32
	var avatarItemIDs []uint32

	if fallbackActor != nil {
		if strings.TrimSpace(fallbackActor.Name) != "" {
			name = strings.TrimSpace(fallbackActor.Name)
		}
		job = fallbackActor.Job
		if fallbackActor.GrowType != 0 {
			grow = fallbackActor.GrowType
		}
		if fallbackActor.Level > 0 {
			lv = fallbackActor.Level
		}
	} else if bs, ok := s.onlineGameSession(charID); ok && bs != nil && strings.TrimSpace(bs.launcherCharacterName) != "" {
		name = strings.TrimSpace(bs.launcherCharacterName)
	}

	if s != nil {
		if repos, ok := s.repositoryGroup(); ok {
			charIDStr := strconv.Itoa(int(charID))
			if repos.Character != nil {
				if rec, found, err := repos.Character.Load(ctx, charIDStr); err == nil && found {
					if strings.TrimSpace(rec.Name) != "" {
						name = strings.TrimSpace(rec.Name)
					}
					if parsedJob, jErr := strconv.Atoi(strings.TrimSpace(rec.Job)); jErr == nil && parsedJob >= 0 && parsedJob <= 15 {
						job = byte(parsedJob)
					}
					if recGrow := byte(numericCharacterStatValue(rec, "grow_type")); recGrow != 0 {
						grow = recGrow
					}
					if rec.Level > 0 {
						lv = byte(max(1, min(90, rec.Level)))
					}
					for _, row := range rec.Roster.Entry.EquipSummary {
						if row.ItemIDOrIcon <= 0 {
							continue
						}
						if row.Slot == currentActorMode0WeaponSlot && weaponItemID == 0 {
							weaponItemID = uint32(row.ItemIDOrIcon)
						}
					}
				}
			}
			if repos.Equipment != nil {
				if eqRec, found, err := repos.Equipment.Load(ctx, charIDStr); err == nil && found {
					// 1. Extract real equipped weapon (appearance slot 12) even when a weapon avatar (slot 10) is also worn.
					for _, entry := range eqRec.Entries {
						if entry.SlotIndex < 0 || entry.ItemID <= 0 {
							continue
						}
						if slot, okSlot := currentActorMode0AppearanceSlot(entry); okSlot && slot == currentActorMode0WeaponSlot {
							if wid := currentActorAppearanceItemID(entry); wid > 0 {
								weaponItemID = wid
								break
							}
						}
					}
					// 2. Extract sorted visual avatar items (slots 0..11, clone-resolved via equipmentRosterSummary).
					rows := equipmentRosterSummary(eqRec)
					for _, row := range rows {
						if row.ItemIDOrIcon <= 0 {
							continue
						}
						if row.Slot >= 0 && row.Slot < currentActorMode0WeaponSlot {
							if len(avatarItemIDs) < botPartyMaxAvatarSlots {
								avatarItemIDs = append(avatarItemIDs, uint32(row.ItemIDOrIcon))
							}
						} else if row.Slot == currentActorMode0WeaponSlot && weaponItemID == 0 {
							weaponItemID = uint32(row.ItemIDOrIcon)
						}
					}
				}
			}
		}
	}

	carrierItem, carrierAPC, targetAPC, normGrow := resolveBotCompanionPlayerClassAPC(slotIdx, job, grow, usedTargetAPC)
	return botPartyCompanionSpec{
		BotCharID:      charID,
		Name:           name,
		Job:            job,
		GrowType:       normGrow,
		Level:          lv,
		PuppetItemID:   carrierItem,
		CarrierAPCCode: carrierAPC,
		TargetAPCCode:  targetAPC,
		WeaponItemID:   weaponItemID,
		AvatarItemIDs:  avatarItemIDs,
	}
}

func encodeBotPartyCompanionWirePacket(action byte, runGen uint32, dungeonID uint32, specs []botPartyCompanionSpec) []byte {
	buf := make([]byte, botPartyCompanionPacketBytes)
	binary.LittleEndian.PutUint32(buf[0:4], botPartyCompanionWireMagic)
	binary.LittleEndian.PutUint16(buf[4:6], botPartyCompanionWireVersion)
	buf[6] = action
	count := len(specs)
	if count > botPartyMaxCompanions {
		count = botPartyMaxCompanions
	}
	if action != botPartyCompanionActionSpawn && action != botPartyCompanionActionSyncUID {
		count = 0
	}
	buf[7] = byte(count)
	binary.LittleEndian.PutUint32(buf[8:12], runGen)
	binary.LittleEndian.PutUint32(buf[12:16], dungeonID)

	for i := 0; i < count; i++ {
		sp := specs[i]
		off := 16 + i*botPartyCompanionEntryBytes
		binary.LittleEndian.PutUint32(buf[off+0:off+4], sp.PuppetItemID)
		binary.LittleEndian.PutUint32(buf[off+4:off+8], sp.CarrierAPCCode)
		binary.LittleEndian.PutUint32(buf[off+8:off+12], sp.TargetAPCCode)
		binary.LittleEndian.PutUint16(buf[off+12:off+14], sp.BotCharID)
		buf[off+14] = sp.Level
		buf[off+15] = sp.Job
		buf[off+16] = sp.GrowType

		avCnt := len(sp.AvatarItemIDs)
		if avCnt > botPartyMaxAvatarSlots {
			avCnt = botPartyMaxAvatarSlots
		}
		buf[off+17] = byte(avCnt)
		binary.LittleEndian.PutUint16(buf[off+18:off+20], 0)
		binary.LittleEndian.PutUint32(buf[off+20:off+24], sp.WeaponItemID)
		for a := 0; a < avCnt; a++ {
			binary.LittleEndian.PutUint32(buf[off+24+a*4:off+28+a*4], sp.AvatarItemIDs[a])
		}

		u16Name := utf16.Encode([]rune(strings.TrimSpace(sp.Name)))
		if len(u16Name) > 31 {
			u16Name = u16Name[:31]
		}
		for j, codeUnit := range u16Name {
			binary.LittleEndian.PutUint16(buf[off+72+j*2:off+74+j*2], codeUnit)
		}
	}
	return buf
}

// handleVirtualBotPeerRequest accepts ordinary party invites sent by human players to town bots!
func (s *Service) handleVirtualBotPeerRequest(
	session *gameSession,
	sourceIdentity boundGameSessionCharacter,
	targetIdentity boundGameSessionCharacter,
	typ uint16,
	parsed party.RequestPeerRequest,
	ordinary bool,
) error {
	botName := ""
	if targetIdentity.session != nil {
		botName = strings.TrimSpace(targetIdentity.session.launcherCharacterName)
	}
	rt := s.activeBotEcosystem()
	var botActor *botManagedActor
	if rt != nil {
		botActor = rt.botActorByCharID(targetIdentity.character)
		if botName == "" && botActor != nil && botActor.Name != "" {
			botName = botActor.Name
		}
	}
	if botName == "" {
		botName = "阿拉德冒险家"
	}

	if !ordinary {
		if rt != nil {
			rt.sendSystemWhisperToPlayer(session, botName, "兄弟我正准备刷图呢~ 想PK切磋直接进【决斗场】频道匹配AI对手，赢了还能涨排位分领奖励！")
		}
		return nil
	}

	// Public Lv.11 Disassembler stalls must stay open at the dungeon gate for everyone to use.
	if botActor != nil && botActor.IsDisjoint {
		if err := s.sendGameUpperRawClassCodec(session, typ, party.BuildRequestPeerAck(), dnfproto.DefaultChannelClassification, true); err != nil {
			return err
		}
		mode := parsed.Mode
		go func() {
			defer recoverBotGoroutine(s, "disjoint-invite-reply")
			time.Sleep(120 * time.Millisecond)
			_ = s.sendBoundPeerFrame(sourceIdentity, 10, 1, []byte{0, 19, mode})
			if rt != nil {
				rt.sendSystemWhisperToPlayer(session, botName, "兄弟我这台11级免费分解机正摆摊营业呢~ 直接右键旁边散步的冒险家邀请组队（或聊天输入 /组队）就能一起进图刷本啦！")
			}
		}()
		return nil
	}

	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return s.sendOrdinaryPeerFailure(session, typ, partyCommandFailureGeneric, parsed.Mode)
	}

	// Reject politely if the bot is already in a different player's active party.
	if existing, inParty := manager.SnapshotByUser(targetIdentity.character, targetIdentity.generation); inParty && len(existing.Members) > 1 {
		if existing.Leader != sourceIdentity.character {
			if rt != nil {
				rt.sendSystemWhisperToPlayer(session, botName, "兄弟我已经在别的队伍里啦，邀请旁边其他冒险家吧~")
			}
			return s.sendOrdinaryPeerFailure(session, typ, partyCommandFailureGeneric, parsed.Mode)
		}
	}

	// Record the native peer request and send RequestPeerAck ("已发出组队请求").
	recordedRequest, inviteRecorded := manager.RecordOnlinePeerRequest(
		targetIdentity.character, targetIdentity.generation,
		sourceIdentity.character, sourceIdentity.generation,
		parsed.Mode,
	)
	if !inviteRecorded {
		return s.sendOrdinaryPeerFailure(session, typ, partyCommandFailureGeneric, parsed.Mode)
	}
	if err := s.sendGameUpperRawClassCodec(session, typ, party.BuildRequestPeerAck(), dnfproto.DefaultChannelClassification, true); err != nil {
		manager.ConsumePeerRequest(targetIdentity.character, targetIdentity.generation, sourceIdentity.character, sourceIdentity.generation, parsed.Mode)
		return err
	}

	s.logGameEvent(session, "game-virtual-bot-party-invite-accepted",
		"type", typ,
		"source_char_id", sourceIdentity.character,
		"bot_char_id", targetIdentity.character,
		"bot_name", botName,
		"mode", parsed.Mode)

	delay := 280 * time.Millisecond
	if testing.Testing() {
		delay = 10 * time.Millisecond
	}
	mode := parsed.Mode
	val0 := parsed.Value0
	go func() {
		defer recoverBotGoroutine(s, "bot-party-accept")
		time.Sleep(delay)
		req, ok := manager.ConsumePeerRequest(
			targetIdentity.character, targetIdentity.generation,
			sourceIdentity.character, sourceIdentity.generation,
			mode,
		)
		if !ok {
			req = recordedRequest
		}
		resp := party.ResponsePeerRequest{
			TargetID: sourceIdentity.character,
			Mode:     mode,
			Value:    val0,
		}
		if err := s.acceptOrdinaryPeerInvite(targetIdentity, sourceIdentity, resp, req); err != nil {
			s.logWarn("dnfbridge virtual bot party accept failed", "bot_char_id", targetIdentity.character, "leader_char_id", sourceIdentity.character, "error", err)
			return
		}
		s.syncVirtualBotPartyUIDsToMembers(sourceIdentity.character)
		if rt != nil {
			greet := botPartyJoinGreetings[rand.IntN(len(botPartyJoinGreetings))]
			time.Sleep(180 * time.Millisecond)
			s.sendBotPartyChatLine(sourceIdentity.character, botName, greet)
		}
	}()
	return nil
}

// syncVirtualBotPartyUIDsToMembers sends a 0x7f31 action=3 frame to all human members of `memberCharID`'s party
// so BotPartyAI.dll marks virtual-bot party slots (including low-ID offline Adventure Squad clones) as UDP Connected!
func (s *Service) syncVirtualBotPartyUIDsToMembers(memberCharID uint16) {
	if s == nil || memberCharID == 0 {
		return
	}
	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return
	}
	snap, found := manager.SnapshotByUser(memberCharID, 0)
	var botSpecs []botPartyCompanionSpec
	var humanSessions []*gameSession
	if found && len(snap.Members) >= 2 {
		for _, m := range snap.Members {
			peer, ok := s.onlineGameSession(m.UserID)
			if !ok || peer == nil {
				continue
			}
			if peer.isVirtualBot {
				botSpecs = append(botSpecs, botPartyCompanionSpec{BotCharID: m.UserID})
			} else if peer.conn != nil {
				humanSessions = append(humanSessions, peer)
			}
		}
	} else if sess, ok := s.onlineGameSession(memberCharID); ok && sess != nil && !sess.isVirtualBot && sess.conn != nil {
		humanSessions = append(humanSessions, sess)
	}
	pkt := encodeBotPartyCompanionWirePacket(botPartyCompanionActionSyncUID, 0, 0, botSpecs)
	for _, hs := range humanSessions {
		_ = s.sendGameUpperRawClassCodec(hs, botPartyCompanionTriggerOpcode, pkt, 0, true)
	}
}

// sendBotPartyChatLine delivers a native Party Chat (`currentPartyChatType = 2`) message from `botName`
// to all real human members currently in `memberCharID`'s party.
func (s *Service) sendBotPartyChatLine(memberCharID uint16, botName string, text string) {
	if s == nil || memberCharID == 0 || strings.TrimSpace(text) == "" {
		return
	}
	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return
	}
	snap, found := manager.SnapshotByUser(memberCharID, 0)
	if !found || len(snap.Members) < 2 {
		return
	}
	nameBytes, okName := currentPartyChatName(botName)
	if !okName {
		nameBytes = encodeBotChatGB18030(botName, rosterNameMaxBytes)
	}
	msgBytes := encodeBotChatGB18030(text, 220)
	if len(nameBytes) == 0 || len(msgBytes) == 0 {
		return
	}
	for _, m := range snap.Members {
		peer, online := s.onlineGameSessionCharacterSnapshot(m.UserID)
		if !online || peer.session == nil || peer.session.isVirtualBot || peer.session.conn == nil {
			continue
		}
		chByte, okCh := currentSessionOwnerChannelField(peer.session)
		if !okCh {
			chByte = 1
		}
		body := buildCurrentPartyChatBody(chByte, nameBytes, msgBytes)
		targetSess := peer.session
		targetPeer := peer
		if targetSess.events != nil && targetSess.events.loop != nil {
			_ = s.tryPostGameSessionCharacterEvent(targetSess, "bot-party-chat", targetPeer.character, targetPeer.generation, func() error {
				if !s.boundGameSessionCharacterCurrent(targetPeer) {
					return nil
				}
				return s.sendGameUpperRawClassCodec(targetSess, currentOfficialWhisperNotifyOpcode, body, 0, true)
			})
		} else {
			_ = s.sendGameUpperRawClassCodec(targetSess, currentOfficialWhisperNotifyOpcode, body, 0, true)
		}
	}
}

// onHumanPartyChatWithBots lets one virtual bot party teammate reply naturally in Party Chat.
func (s *Service) onHumanPartyChatWithBots(session *gameSession, state party.RuntimePartySnapshot, senderName string, rawMessage []byte) {
	if s == nil || session == nil {
		return
	}
	rt := s.activeBotEcosystem()
	if rt == nil {
		return
	}
	msg := decodeBotChatGB18030(rawMessage)
	if msg == "" {
		return
	}
	var botMembers []*botManagedActor
	for _, m := range state.Members {
		if m.UserID == session.selectedCharacterID {
			continue
		}
		if peer, ok := s.onlineGameSession(m.UserID); ok && peer != nil && peer.isVirtualBot {
			if actor := rt.botActorByCharID(m.UserID); actor != nil {
				botMembers = append(botMembers, actor)
			}
		}
	}
	if len(botMembers) == 0 {
		return
	}
	chosen := botMembers[rand.IntN(len(botMembers))]
	senderID := session.selectedCharacterID
	go func() {
		defer recoverBotGoroutine(s, "bot-party-chat-reply")
		reply := rt.generateBotSocialReply(senderID, senderName, chosen, msg, false)
		if strings.TrimSpace(reply) == "" {
			return
		}
		time.Sleep(450 * time.Millisecond)
		s.sendBotPartyChatLine(senderID, chosen.Name, reply)
	}()
}

func (rt *botEcosystemRuntime) isBotInActiveParty(botCharID uint16) bool {
	if rt == nil || rt.service == nil || botCharID == 0 {
		return false
	}
	manager := rt.service.runtimePartyManagerForService()
	if manager == nil {
		return false
	}
	if snap, found := manager.SnapshotByUser(botCharID, 0); found && len(snap.Members) >= 2 {
		return true
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, grp := range rt.stashedPartyCompanions {
		if grp == nil {
			continue
		}
		for _, c := range grp.Companions {
			if c.BotCharID == botCharID {
				return true
			}
		}
	}
	return false
}

// isPvPArenaChannelType returns true for Traditional Colosseum (type 24) and Ranked Arena (type 8) channels.
func isPvPArenaChannelType(chType int) bool {
	return chType == 8 || chType == 24
}

// pruneBotOnlyRuntimeParties ensures that if all real human players leave/kick/disconnect from a party
// — OR switch to a different channel / PvP Arena channel where town virtual bots cannot coexist —
// any remaining virtual bots immediately leave, and any 1-human solo remnant disbands cleanly.
func (s *Service) pruneBotOnlyRuntimeParties() {
	if s == nil {
		return
	}
	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return
	}
	for _, snap := range manager.Snapshots() {
		if snap.ID == 0 || len(snap.Members) == 0 {
			continue
		}
		var humanSessList []*gameSession
		var humanIDs []uint16
		var botIDs []uint16
		for _, m := range snap.Members {
			sess, ok := s.onlineGameSession(m.UserID)
			if ok && sess != nil && !sess.isVirtualBot && sess.conn != nil && !sess.loginRevoked.Load() {
				humanSessList = append(humanSessList, sess)
				humanIDs = append(humanIDs, m.UserID)
			} else if ok && sess != nil && sess.isVirtualBot {
				botIDs = append(botIDs, m.UserID)
			}
		}
		if len(botIDs) == 0 {
			continue
		}
		var botsToRemove []uint16
		for _, bid := range botIDs {
			botSess, ok := s.onlineGameSession(bid)
			if !ok || botSess == nil {
				botsToRemove = append(botsToRemove, bid)
				continue
			}
			sameTownChannelHuman := false
			for _, hs := range humanSessList {
				if hs.channel.ID == botSess.channel.ID && !isPvPArenaChannelType(int(hs.channel.Type)) {
					sameTownChannelHuman = true
					break
				}
			}
			if !sameTownChannelHuman {
				botsToRemove = append(botsToRemove, bid)
			}
		}
		if len(botsToRemove) == 0 {
			continue
		}
		removedAllBots := len(botsToRemove) == len(botIDs)
		for _, bid := range botsToRemove {
			res := manager.LeaveCurrent(bid)
			if botSess, ok := s.onlineGameSession(bid); ok && botSess != nil {
				storeRuntimePartyState(botSess, alignedcmd.PartyState{})
				s.invalidateTownMode0Character(bid)
			}
			if res.Party.ID > 0 && (!removedAllBots || len(humanIDs) >= 2) {
				s.publishRuntimePartyMembershipSnapshot(res.Party)
			}
		}
		// If removing the virtual town bots left only 1 solo human (e.g. switched channel or entered Arena),
		// disband the 1-person party cleanly so Arena matchmaking/room creation is never blocked!
		if removedAllBots && len(humanIDs) == 1 {
			soleID := humanIDs[0]
			manager.LeaveCurrent(soleID)
			if hs := humanSessList[0]; hs != nil {
				storeRuntimePartyState(hs, alignedcmd.PartyState{})
				s.invalidateTownMode0Character(soleID)
			}
		}
	}
}

func (s *Service) onHumanChannelReconnectBotPartyCleanup(session *gameSession) {
	if s == nil || session == nil || session.isVirtualBot || session.selectedCharacterID == 0 {
		return
	}
	charID := session.selectedCharacterID
	if rt := s.activeBotEcosystem(); rt != nil {
		rt.mu.Lock()
		delete(rt.stashedPartyCompanions, charID)
		rt.mu.Unlock()
	}
	s.pruneBotOnlyRuntimeParties()
}

func (s *Service) onHumanDisconnectBotPartyCleanup(charID uint16) {
	if s == nil || charID == 0 {
		return
	}
	if rt := s.activeBotEcosystem(); rt != nil {
		rt.mu.Lock()
		delete(rt.stashedPartyCompanions, charID)
		rt.mu.Unlock()
	}
	s.pruneBotOnlyRuntimeParties()
}

// relocateBotToLeaderSpot moves a virtual bot smoothly to follow its human party leader in town
// without reallocating `bot.Session` or changing `characterGeneration`, and uses `op23` area-change
// notifications (never `op6` leave) when crossing town areas so `CParty` stays intact!
func (rt *botEcosystemRuntime) relocateBotToLeaderSpot(
	bot *botManagedActor,
	leaderSession *gameSession,
	targetChannelID int,
	targetTownID byte,
	targetAreaID byte,
	targetX uint16,
	targetY uint16,
	slotIdx int,
) {
	s := rt.service
	if s == nil || s.onlinePlayers == nil || bot == nil || bot.Session == nil || bot.IsDisjoint {
		return
	}
	offsetsX := [4]int{-55, 55, -95, 95}
	offsetsY := [4]int{16, -16, -22, 22}
	ox := offsetsX[slotIdx%4]
	oy := offsetsY[slotIdx%4]
	nx := uint16(max(55, int(targetX)+ox))
	ny := uint16(max(55, int(targetY)+oy))
	dir := byte(5)
	if int(nx) > int(targetX) {
		dir = 4
	}

	sameBucket := bot.ChannelID == targetChannelID && bot.TownID == targetTownID && bot.AreaID == targetAreaID
	if sameBucket {
		dx := int(nx) - int(bot.PosX)
		dy := int(ny) - int(bot.PosY)
		if dx >= -28 && dx <= 28 && dy >= -18 && dy <= 18 {
			return
		}
		if dx > 220 || dx < -220 || dy > 80 || dy < -80 {
			// Large jump inside same area: snap closer smoothly
			bot.PosX, bot.PosY, bot.Direction = nx, ny, dir
		} else {
			bot.PosX = uint16(max(55, int(bot.PosX)+dx))
			bot.PosY = uint16(max(55, int(bot.PosY)+dy))
			bot.Direction = dir
		}
		bot.Session.townMu.Lock()
		bot.Session.townPositionSnapshot.PositionX = bot.PosX
		bot.Session.townPositionSnapshot.PositionY = bot.PosY
		bot.Session.townPositionSnapshot.MovementCode = bot.Direction
		bot.Session.townMu.Unlock()
		mover, watchers, count := s.onlinePlayers.updateVisualPosition(bot.CharID, bot.Session, bot.PosX, bot.PosY, bot.Direction, 120)
		if len(watchers) > 0 {
			s.broadcastTownPlayerMove(&mover, watchers, count)
		}
		return
	}

	// Cross-area (or cross-channel) town transition: preserve `bot.Session` & `characterGeneration`!
	if leaderSession != nil && leaderSession.channel.ID > 0 && bot.ChannelID != targetChannelID {
		ch := leaderSession.channel
		ownerByte := byte(1)
		if ch.ID > 0 && ch.ID <= 255 {
			ownerByte = byte(ch.ID)
		}
		bot.ChannelID = ch.ID
		bot.Session.channel = ch
		bot.Session.residentChannel = ch
		bot.Session.connectionTownActorOwnerChannel = ownerByte
		bot.Session.townActorOwnerChannel = ownerByte
	}

	botPartyState := s.runtimePartyStateForSession(bot.Session)
	_, oldOthers := s.onlinePlayers.LeaveArea(bot.CharID)
	bot.TownID = targetTownID
	bot.AreaID = targetAreaID
	bot.PosX = nx
	bot.PosY = ny
	bot.Direction = dir
	bot.Session.townMu.Lock()
	bot.Session.townPositionSnapshot.TownID = targetTownID
	bot.Session.townPositionSnapshot.AreaID = targetAreaID
	bot.Session.townPositionSnapshot.PositionX = nx
	bot.Session.townPositionSnapshot.PositionY = ny
	bot.Session.townPositionSnapshot.MovementCode = dir
	bot.Session.townPositionSnapshot.PositionValid = true
	bot.Session.townMu.Unlock()

	info := &onlinePlayerInfo{
		CharacterID: bot.CharID,
		AccountID:   bot.AccountID,
		Name:        bot.Name,
		Job:         bot.Job,
		GrowType:    bot.GrowType,
		Level:       bot.Level,
		TownID:      targetTownID,
		AreaID:      targetAreaID,
		Instance:    0,
		ChannelID:   bot.ChannelID,
		PositionX:   nx,
		PositionY:   ny,
		Direction:   dir,
		AreaState:   3,
		MotionState: 120,
		Session:     bot.Session,
	}
	info.visualOrdinary = s.ordinaryVisualTown(*info)
	newOthers := s.onlinePlayers.EnterArea(info)
	if len(oldOthers) > 0 {
		if botPartyState.PartyID > 0 {
			s.broadcastTownPlayerAreaChange(info, oldOthers, botPartyState)
		} else {
			s.broadcastTownPlayerLeave(bot.CharID, oldOthers)
		}
	}
	s.broadcastTownPlayerEnter(info, newOthers)

	// Refresh authoritative party roster (op153+op9) on same-area human party peers so HUD & minimap stay bound.
	if botPartyState.PartyID > 0 {
		for i := range newOthers {
			peer := newOthers[i]
			if peer.Session == nil || peer.Session.isVirtualBot || peer.Session.conn == nil {
				continue
			}
			if !containsRuntimePartyMember(runtimePartyMembers(botPartyState), peer.CharacterID) {
				continue
			}
			peerSnap := peer
			s.queueTownPeerDelivery(peerSnap, "bot_party_follow_area_roster_rebind", nil, func() error {
				pState := s.townCopresenceActorPartyState(peerSnap.Session)
				if pState.PartyID != botPartyState.PartyID {
					return nil
				}
				return s.sendRuntimePartyRosterLocal(peerSnap.Session, pState, "bot_party_follow_area_roster_rebind")
			})
		}
	}
}

func (rt *botEcosystemRuntime) tickBotPartyFollow() {
	s := rt.service
	if s == nil || s.onlinePlayers == nil {
		return
	}
	s.pruneBotOnlyRuntimeParties()
	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return
	}
	for _, snap := range manager.Snapshots() {
		if snap.ID == 0 || len(snap.Members) < 2 {
			continue
		}
		leaderSess, ok := s.onlineGameSession(snap.Leader)
		if !ok || leaderSess == nil || leaderSess.isVirtualBot || leaderSess.conn == nil {
			continue
		}
		if s.sessionHasActiveDungeonRuntime(leaderSess) || leaderSess.enterSelectDungeonSent {
			continue
		}
		leaderInfo, hasPos := s.onlinePlayers.PlayerForCharacter(snap.Leader)
		if !hasPos || leaderInfo.Instance != 0 {
			// Skip Seria's private per-character room (`Instance != 0`); bots wait right outside in town.
			continue
		}
		slotIdx := 0
		for _, m := range snap.Members {
			if m.UserID == snap.Leader {
				continue
			}
			bot := rt.botActorByCharID(m.UserID)
			if bot == nil || bot.Session == nil || !bot.Session.isVirtualBot {
				continue
			}
			rt.relocateBotToLeaderSpot(
				bot,
				leaderSess,
				leaderInfo.ChannelID,
				leaderInfo.TownID,
				leaderInfo.AreaID,
				leaderInfo.PositionX,
				leaderInfo.PositionY,
				slotIdx,
			)
			slotIdx++
		}
	}
}

func (s *Service) onHumanTownAreaChangedFollowBots(session *gameSession, townID, areaID byte, posX, posY int16, areaInstance uint32) {
	if s == nil || session == nil || session.isVirtualBot || areaInstance != 0 {
		return
	}
	rt := s.activeBotEcosystem()
	if rt == nil {
		return
	}
	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return
	}
	snap, found := manager.SnapshotByUser(session.selectedCharacterID, 0)
	if !found || len(snap.Members) < 2 || snap.Leader != session.selectedCharacterID {
		return
	}
	chID := currentTownPresenceChannelID(session)
	px := uint16(max(60, int(posX)))
	py := uint16(max(60, int(posY)))
	go func() {
		defer recoverBotGoroutine(s, "bot-party-area-follow")
		time.Sleep(180 * time.Millisecond)
		slotIdx := 0
		for _, m := range snap.Members {
			if m.UserID == snap.Leader {
				continue
			}
			if bot := rt.botActorByCharID(m.UserID); bot != nil && bot.Session != nil && bot.Session.isVirtualBot {
				rt.relocateBotToLeaderSpot(bot, session, chID, townID, areaID, px, py, slotIdx)
				slotIdx++
			}
		}
	}()
}

// stashPartyBotsBeforeDungeonSelect detaches virtual bot members from `RuntimePartyManager`
// right before opening the dungeon selector (`op15`) or starting dungeon selection (`op16`),
// preventing P2P UDP deadlocks while preserving all bot companion specs for in-dungeon spawning
// and post-dungeon party restoration.
func (s *Service) stashPartyBotsBeforeDungeonSelect(session *gameSession, source string) {
	if s == nil || session == nil || session.isVirtualBot || session.selectedCharacterID == 0 {
		return
	}
	rt := s.activeBotEcosystem()
	if rt == nil {
		return
	}
	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return
	}
	leaderID := session.selectedCharacterID
	snap, found := manager.SnapshotByUser(leaderID, 0)
	if !found || len(snap.Members) < 2 || snap.Leader != leaderID {
		return
	}

	var botMembers []party.RuntimePartyMember
	var humanCount int
	for _, m := range snap.Members {
		peerSess, ok := s.onlineGameSession(m.UserID)
		if ok && peerSess != nil && peerSess.isVirtualBot {
			botMembers = append(botMembers, m)
		} else if ok && peerSess != nil && !peerSess.isVirtualBot {
			humanCount++
		}
	}
	if len(botMembers) == 0 {
		if humanCount >= 2 {
			// Pure multi-human party entering a dungeon: purge any stale solo stashed
			// companions left behind from an earlier ESC-cancelled dungeon selector so
			// old AI bots never spawn or clear CParty inside a human-only party run.
			rt.mu.Lock()
			for _, m := range snap.Members {
				delete(rt.stashedPartyCompanions, m.UserID)
			}
			rt.mu.Unlock()
		}
		return
	}

	refLevel := 85
	if s.onlinePlayers != nil {
		if lInfo, ok := s.onlinePlayers.PlayerForCharacter(leaderID); ok && lInfo.Level > 0 {
			refLevel = int(lInfo.Level)
		}
	}
	usedTargetAPC := make(map[uint32]bool, 4)
	specs := make([]botPartyCompanionSpec, 0, len(botMembers))
	loadCtx, cancelLoad := context.WithTimeout(context.Background(), 2*time.Second)
	for slotIdx, bm := range botMembers {
		actor := rt.botActorByCharID(bm.UserID)
		specs = append(specs, s.loadGroupedPlayerCombatSpec(loadCtx, slotIdx, bm.UserID, refLevel, actor, usedTargetAPC))
	}
	cancelLoad()

	deferClientPartyClear := (humanCount <= 1 && source == "select_dungeon_op16")
	runGen := rt.botCompanionRunSeq.Add(1)
	rt.mu.Lock()
	rt.stashedPartyCompanions[leaderID] = &botStashedPartyGroup{
		LeaderCharID:          leaderID,
		RunGeneration:         runGen,
		Companions:            specs,
		DeferClientPartyClear: deferClientPartyClear,
		StashedAt:             time.Now(),
	}
	rt.mu.Unlock()

	// Cleanly remove virtual bots from server-side RuntimePartyManager before P2P barrier / selector checks run.
	// When `deferClientPartyClear` is true (`select_dungeon_op16` with 1 human + 1..3 bots), we intentionally
	// keep the 4-member CParty snapshot intact on the client through `op28`+`op29` (`CStageLoading`) so the
	// Dungeon Loading Screen displays all 4 teammates' character loading cards and 0%->100% progress bars,
	// and defer `sendRuntimePartySnapshot(session, empty)` until Room 1 `FinishLoading` (`op37`) arrives!
	for _, bm := range botMembers {
		prevState := runtimePartyStateSnapshot(session)
		botIdentity, ok := s.onlineGameSessionCharacterSnapshot(bm.UserID)
		var nextState alignedcmd.PartyState
		var res party.RuntimePartyResult
		var removed bool
		if ok {
			nextState, res, removed = s.leaveManagedRuntimeParty(botIdentity, "bot_stash_"+source)
		}
		if !removed {
			res = manager.LeaveCurrent(bm.UserID)
			if res.OK {
				removed = true
				if !res.Disbanded && res.Party.ID != 0 {
					nextState = s.publishRuntimePartyMembershipSnapshot(res.Party)
				}
			}
		}
		if botSess, ok := s.onlineGameSession(bm.UserID); ok && botSess != nil {
			storeRuntimePartyState(botSess, alignedcmd.PartyState{})
		}
		if humanCount >= 2 && nextState.PartyID > 0 {
			s.syncRuntimePartyUDPRelay(nextState)
			_ = s.broadcastRuntimePartyMemberRemoved(prevState, nextState, bm.UserID, nil)
		} else if !deferClientPartyClear {
			_ = s.sendRuntimePartyMemberRemoved(session, bm.UserID, nextState)
		}
	}

	// When only 1 human (the leader) remains, retire any lingering 1-member singleton lobby so the
	// leader enters the dungeon cleanly as a solo owner on the server with zero P2P wait!
	if humanCount <= 1 {
		if snapAfter, stillIn := manager.SnapshotByUser(leaderID, 0); stillIn && len(snapAfter.Members) <= 1 {
			_ = manager.LeaveCurrent(leaderID)
		}
		if leaderIdentity, ok := s.boundGameSessionCharacterSnapshot(session); ok {
			s.clearRuntimePartyProjection(leaderIdentity.character, leaderIdentity.generation)
		}
		storeRuntimePartyState(session, alignedcmd.PartyState{})
		if !deferClientPartyClear {
			_ = s.sendRuntimePartySnapshot(session, alignedcmd.PartyState{})
		}
	}

	s.logInfo("dnfbridge stashed virtual bot party companions for dungeon entry",
		"source", source,
		"leader_char_id", leaderID,
		"bot_count", len(specs),
		"remaining_humans", humanCount,
		"run_generation", runGen)
}

// prepareBotCompanionsForDungeonSelect ensures virtual bots are stashed on direct `op16` entry
// AND bumps `RunGeneration` on "再次挑战" / "选择其他地下城" so each new dungeon run spawns fresh AI companions.
func (s *Service) prepareBotCompanionsForDungeonSelect(session *gameSession, isLeaderRequest bool, source string) {
	if s == nil || session == nil || session.isVirtualBot || !isLeaderRequest {
		return
	}
	s.stashPartyBotsBeforeDungeonSelect(session, source)
	rt := s.activeBotEcosystem()
	if rt == nil {
		return
	}
	rt.mu.Lock()
	if grp := rt.stashedPartyCompanions[session.selectedCharacterID]; grp != nil && len(grp.Companions) > 0 {
		grp.RunGeneration = rt.botCompanionRunSeq.Add(1)
	}
	rt.mu.Unlock()
}

// onDungeonFinishLoadingBotCompanions runs right after Room 1 `FinishLoading` (`op37` + `op30`) completes:
//  1. Pre-arms a 30-minute `currentDungeonPuppetLease` on `session` and `dungeonPartyInstance`
//     so 100% of `0x111` (AICharacter) and `0x211` (summon) kills are accepted by the room-clear ledger;
//  2. Sends the 256-byte `class0 0x7f31` `BPA1` packet to `BotPartyAI.dll` to spawn & rename the AI teammates.
func (s *Service) onDungeonFinishLoadingBotCompanions(session *gameSession) {
	if s == nil || session == nil || session.isVirtualBot || session.conn == nil {
		return
	}
	rt := s.activeBotEcosystem()
	if rt == nil {
		return
	}
	rt.mu.Lock()
	var specs []botPartyCompanionSpec
	var runGen uint32
	var deferClientClear bool
	var alreadyDispatched bool
	if grp := rt.stashedPartyCompanions[session.selectedCharacterID]; grp != nil && len(grp.Companions) > 0 {
		if grp.DispatchedRunGen == grp.RunGeneration && grp.RunGeneration != 0 {
			alreadyDispatched = true
		} else {
			specs = append([]botPartyCompanionSpec(nil), grp.Companions...)
			runGen = grp.RunGeneration
			deferClientClear = grp.DeferClientPartyClear
			grp.DeferClientPartyClear = false
			grp.DispatchedRunGen = grp.RunGeneration
		}
	}
	rt.mu.Unlock()
	if alreadyDispatched || len(specs) == 0 {
		return
	}

	now := s.currentDungeonPuppetNow()
	var dungeonID uint32
	session.dungeon.mu.Lock()
	runtime := session.dungeon.runtime
	if runtime != nil && dungeonRuntimeOwnsCharacter(runtime, session.selectedCharacterID) {
		dungeonID = uint32(runtime.Dungeon.ID)
		lease := &currentDungeonPuppetLease{
			CharacterID: session.selectedCharacterID,
			ItemID:      specs[0].PuppetItemID,
			APC:         int64(specs[0].TargetAPCCode),
			ExpiresAt:   now.Add(30 * time.Minute),
		}
		session.puppetLease = lease
		if inst := runtime.lockPartyDungeonInstance(); inst != nil {
			inst.puppetLease = lease
			unlockPartyDungeonInstance(inst)
		}
	}
	session.dungeon.mu.Unlock()
	if dungeonID == 0 {
		return
	}

	// Send `BPA1` Spawn FIRST so `BotPartyAI.dll` activates `g_activeRunGen` (which suppresses any
	// "已退出队伍 / 队伍已解散" chat notice) right before clearing client `CParty` post-loading!
	pkt := encodeBotPartyCompanionWirePacket(botPartyCompanionActionSpawn, runGen, dungeonID, specs)
	if err := s.sendGameUpperRawClassCodec(session, botPartyCompanionTriggerOpcode, pkt, 0, true); err != nil {
		s.logWarn("dnfbridge bot party companion 0x7f31 trigger write failed",
			"char_id", session.selectedCharacterID,
			"dungeon_id", dungeonID,
			"error", err)
		return
	}
	if deferClientClear {
		_ = s.sendRuntimePartySnapshot(session, alignedcmd.PartyState{})
	}
	s.logInfo("dnfbridge bot party AI companions dispatched to client plugin",
		"char_id", session.selectedCharacterID,
		"dungeon_id", dungeonID,
		"run_generation", runGen,
		"companion_count", len(specs))
}

// restorePartyBotsOnTownReturn runs when the human leader finishes loading back in town
// (after clearing/exiting a dungeon or cancelling the dungeon selector via ESC).
func (s *Service) restorePartyBotsOnTownReturn(session *gameSession) {
	if s == nil || session == nil || session.isVirtualBot || session.conn == nil || session.selectedCharacterID == 0 {
		return
	}
	if currentDungeonSceneActive(session) {
		return
	}
	rt := s.activeBotEcosystem()
	if rt == nil {
		return
	}
	leaderID := session.selectedCharacterID
	rt.mu.Lock()
	grp := rt.stashedPartyCompanions[leaderID]
	delete(rt.stashedPartyCompanions, leaderID)
	rt.mu.Unlock()
	if grp == nil || len(grp.Companions) == 0 || isPvPArenaChannelType(int(session.channel.Type)) {
		return
	}

	// Tell BotPartyAI.dll to clear its active dungeon companion state.
	clearPkt := encodeBotPartyCompanionWirePacket(botPartyCompanionActionClear, grp.RunGeneration, 0, nil)
	_ = s.sendGameUpperRawClassCodec(session, botPartyCompanionTriggerOpcode, clearPkt, 0, true)

	// Relocate the stashed bots to the leader's town area and re-join them into RuntimePartyManager!
	chID := currentTownPresenceChannelID(session)
	var townID, areaID byte = 39, 0
	var px, py uint16 = 460, 260
	var inSharedStreet bool
	if s.onlinePlayers != nil {
		if lInfo, ok := s.onlinePlayers.PlayerForCharacter(leaderID); ok {
			townID, areaID = lInfo.TownID, lInfo.AreaID
			px, py = lInfo.PositionX, lInfo.PositionY
			inSharedStreet = (lInfo.Instance == 0)
		}
	}

	var firstBotName string
	rejoined := 0
	for idx, sp := range grp.Companions {
		bot := rt.botActorByCharID(sp.BotCharID)
		if bot == nil || bot.Session == nil || !bot.Session.isVirtualBot || bot.IsDisjoint {
			continue
		}
		if inSharedStreet {
			rt.relocateBotToLeaderSpot(bot, session, chID, townID, areaID, px, py, idx)
		} else if session.channel.ID > 0 && bot.ChannelID != session.channel.ID {
			ch := session.channel
			ownerByte := byte(1)
			if ch.ID > 0 && ch.ID <= 255 {
				ownerByte = byte(ch.ID)
			}
			bot.ChannelID = ch.ID
			bot.Session.channel = ch
			bot.Session.residentChannel = ch
			bot.Session.connectionTownActorOwnerChannel = ownerByte
			bot.Session.townActorOwnerChannel = ownerByte
		}
		state, result, ok := s.createOrJoinManagedRuntimeParty(bot.Session, session)
		if !ok {
			continue
		}
		_ = s.projectAcceptedParty(bot.Session, bot.Session, session, 11, state, result)
		if firstBotName == "" {
			firstBotName = bot.Name
		}
		rejoined++
	}
	if rejoined > 0 && firstBotName != "" {
		s.syncVirtualBotPartyUIDsToMembers(leaderID)
		s.logInfo("dnfbridge restored virtual bot party companions on town return",
			"leader_char_id", leaderID,
			"rejoined_bots", rejoined)
		greet := botPartyReturnGreetings[rand.IntN(len(botPartyReturnGreetings))]
		go func() {
			defer recoverBotGoroutine(s, "bot-party-return-greet")
			time.Sleep(350 * time.Millisecond)
			s.sendBotPartyChatLine(leaderID, firstBotName, greet)
		}()
	}
}

// quickAssembleBotPartyForSession handles `/组队 [1..3]` anywhere in town (even inside Seria's Room!).
func (rt *botEcosystemRuntime) quickAssembleBotPartyForSession(session *gameSession, desiredCount int) (int, []string, error) {
	s := rt.service
	if s == nil || session == nil || session.selectedCharacterID == 0 {
		return 0, nil, fmt.Errorf("角色会话未就绪")
	}
	if currentDungeonSceneActive(session) || session.enterSelectDungeonSent {
		return 0, nil, fmt.Errorf("请先回到城镇再召集假人队友")
	}
	if desiredCount <= 0 || desiredCount > botPartyMaxCompanions {
		desiredCount = botPartyMaxCompanions
	}
	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return 0, nil, fmt.Errorf("组队管理器未就绪")
	}
	leaderID := session.selectedCharacterID
	existingCount := 1
	existingMembers := map[uint16]bool{leaderID: true}
	if snap, found := manager.SnapshotByUser(leaderID, 0); found && len(snap.Members) > 0 {
		if snap.Leader != leaderID {
			return 0, nil, fmt.Errorf("只有队长可以召集假人队友")
		}
		existingCount = len(snap.Members)
		for _, m := range snap.Members {
			existingMembers[m.UserID] = true
		}
	}
	slotsFree := 4 - existingCount
	if slotsFree <= 0 {
		return 0, nil, fmt.Errorf("当前队伍已满4人")
	}
	if desiredCount > slotsFree {
		desiredCount = slotsFree
	}

	rt.mu.Lock()
	candidates := make([]*botManagedActor, 0, len(rt.townBots)+len(rt.offlineClones))
	var ownAlts []*botManagedActor
	for _, b := range rt.offlineClones {
		if b != nil && b.Session != nil && !b.IsDisjoint && !existingMembers[b.CharID] {
			if session.accountID != "" && b.AccountID == session.accountID {
				ownAlts = append(ownAlts, b)
			} else {
				candidates = append(candidates, b)
			}
		}
	}
	for _, b := range rt.townBots {
		if b != nil && b.Session != nil && !b.IsDisjoint && !existingMembers[b.CharID] {
			candidates = append(candidates, b)
		}
	}
	rt.mu.Unlock()

	// Filter out bots already in someone else's party, prioritizing the player's own offline Adventure Squad
	// characters first (if available) and at least 1 buffer (Nen Master / Crusader / Female Crusader / Paladin)!
	var filteredOwn, buffers, dps []*botManagedActor
	for _, b := range ownAlts {
		if !rt.isBotInActiveParty(b.CharID) {
			filteredOwn = append(filteredOwn, b)
		}
	}
	for _, b := range candidates {
		if rt.isBotInActiveParty(b.CharID) {
			continue
		}
		baseGrow := b.GrowType & 0x0F
		isBuffer := (b.Job == 1 && baseGrow == 1) || (b.Job == 4 && baseGrow == 1) || (b.Job == 14 && baseGrow == 1) || (b.Job == 12 && baseGrow == 3)
		if isBuffer {
			buffers = append(buffers, b)
		} else {
			dps = append(dps, b)
		}
	}
	rand.Shuffle(len(buffers), func(i, j int) { buffers[i], buffers[j] = buffers[j], buffers[i] })
	rand.Shuffle(len(dps), func(i, j int) { dps[i], dps[j] = dps[j], dps[i] })

	var picked []*botManagedActor
	for _, b := range filteredOwn {
		if len(picked) >= desiredCount {
			break
		}
		picked = append(picked, b)
	}
	if len(buffers) > 0 && len(picked) < desiredCount {
		picked = append(picked, buffers[0])
		buffers = buffers[1:]
	}
	pool := append(dps, buffers...)
	for _, b := range pool {
		if len(picked) >= desiredCount {
			break
		}
		picked = append(picked, b)
	}
	if len(picked) == 0 {
		return 0, nil, fmt.Errorf("当前没有空闲的城镇冒险家可入队")
	}

	chID := currentTownPresenceChannelID(session)
	var townID, areaID byte = 39, 0
	var px, py uint16 = 460, 260
	var inSharedStreet bool
	if s.onlinePlayers != nil {
		if lInfo, ok := s.onlinePlayers.PlayerForCharacter(leaderID); ok {
			townID, areaID = lInfo.TownID, lInfo.AreaID
			px, py = lInfo.PositionX, lInfo.PositionY
			inSharedStreet = (lInfo.Instance == 0)
		}
	}

	var joinedNames []string
	for idx, bot := range picked {
		if inSharedStreet {
			rt.relocateBotToLeaderSpot(bot, session, chID, townID, areaID, px, py, idx)
		} else if session.channel.ID > 0 && bot.ChannelID != session.channel.ID {
			ch := session.channel
			ownerByte := byte(1)
			if ch.ID > 0 && ch.ID <= 255 {
				ownerByte = byte(ch.ID)
			}
			bot.ChannelID = ch.ID
			bot.Session.channel = ch
			bot.Session.residentChannel = ch
			bot.Session.connectionTownActorOwnerChannel = ownerByte
			bot.Session.townActorOwnerChannel = ownerByte
		}
		state, result, ok := s.createOrJoinManagedRuntimeParty(bot.Session, session)
		if !ok {
			continue
		}
		_ = s.projectAcceptedParty(bot.Session, bot.Session, session, 11, state, result)
		joinedNames = append(joinedNames, bot.Name)
	}
	if len(joinedNames) == 0 {
		return 0, nil, fmt.Errorf("入队同步未成功，请走出赛丽亚房间到街道重试")
	}
	s.syncVirtualBotPartyUIDsToMembers(leaderID)
	firstBot := joinedNames[0]
	go func() {
		defer recoverBotGoroutine(s, "bot-party-join-greet")
		time.Sleep(250 * time.Millisecond)
		s.sendBotPartyChatLine(leaderID, firstBot, botPartyJoinGreetings[rand.IntN(len(botPartyJoinGreetings))])
	}()
	return len(joinedNames), joinedNames, nil
}

func (rt *botEcosystemRuntime) dismissBotsFromPlayerParty(session *gameSession) int {
	s := rt.service
	if s == nil || session == nil || session.selectedCharacterID == 0 {
		return 0
	}
	leaderID := session.selectedCharacterID
	rt.mu.Lock()
	delete(rt.stashedPartyCompanions, leaderID)
	rt.mu.Unlock()

	manager := s.runtimePartyManagerForService()
	if manager == nil {
		return 0
	}
	snap, found := manager.SnapshotByUser(leaderID, 0)
	if !found || len(snap.Members) < 2 {
		return 0
	}
	removedCount := 0
	for _, m := range snap.Members {
		if m.UserID == leaderID {
			continue
		}
		peerSess, ok := s.onlineGameSession(m.UserID)
		if !ok || peerSess == nil || !peerSess.isVirtualBot {
			continue
		}
		botIdentity, okID := s.onlineGameSessionCharacterSnapshot(m.UserID)
		var nextState alignedcmd.PartyState
		var removed bool
		if okID {
			nextState, _, removed = s.leaveManagedRuntimeParty(botIdentity, "slash_dismiss_bots")
		}
		if !removed {
			res := manager.LeaveCurrent(m.UserID)
			if res.OK {
				removed = true
				if !res.Disbanded && res.Party.ID != 0 {
					nextState = s.publishRuntimePartyMembershipSnapshot(res.Party)
				}
			}
		}
		storeRuntimePartyState(peerSess, alignedcmd.PartyState{})
		_ = s.sendRuntimePartyMemberRemoved(session, m.UserID, nextState)
		removedCount++
	}
	if snapAfter, stillIn := manager.SnapshotByUser(leaderID, 0); stillIn && len(snapAfter.Members) <= 1 {
		_ = manager.LeaveCurrent(leaderID)
		if leaderIdentity, ok := s.boundGameSessionCharacterSnapshot(session); ok {
			s.clearRuntimePartyProjection(leaderIdentity.character, leaderIdentity.generation)
		}
		storeRuntimePartyState(session, alignedcmd.PartyState{})
		_ = s.sendRuntimePartySnapshot(session, alignedcmd.PartyState{})
	}
	s.syncVirtualBotPartyUIDsToMembers(leaderID)
	return removedCount
}
