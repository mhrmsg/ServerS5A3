package dnfbridge

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"longheng.io/server/internal/modules/dnf/channelcatalog"
	dnfexpertjob "longheng.io/server/internal/modules/dnf/expertjob"
	dnfpvf "longheng.io/server/internal/modules/dnf/pvf"
	dnfrepo "longheng.io/server/internal/modules/dnf/repository"
	"longheng.io/server/internal/modules/dnf/worldmap"
)

const (
	botEcosystemEnv       = "DNFBRIDGE_BOT_ECOSYSTEM"
	botFameRankingEnv     = "DNFBRIDGE_BOT_FAME_RANKING"
	botFreeCompanionEnv   = "DNFBRIDGE_BOT_FREE_COMPANION"
	botSocialAPIURLEnv    = "DNFBRIDGE_BOT_SOCIAL_API_URL"
	botSocialAPIKeyEnv    = "DNFBRIDGE_BOT_SOCIAL_API_KEY"
	botSocialModelEnv     = "DNFBRIDGE_BOT_SOCIAL_MODEL"
	botPoolAccountID      = "__dnf_bot_pool__"
	botMarketAccountID    = "__dnf_bot_market__"
	botDisjointAccountID  = "__dnf_bot_disjoint__"
	botCharIDBase         = uint16(45001)
	botDisjointCharIDBase = uint16(45301)
	botMarketCharIDBase   = uint16(45401)
)

func botEcosystemEnabled() bool {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(botEcosystemEnv)))
	switch raw {
	case "on", "1", "true", "yes":
		return true
	case "off", "0", "false", "no", "disabled":
		return false
	default:
		return !testing.Testing()
	}
}

func botFameRankingEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(botFameRankingEnv))) {
	case "on", "1", "true", "yes":
		return true
	default:
		return false
	}
}

func botFreeCompanionEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(botFreeCompanionEnv))) {
	case "off", "0", "false", "no":
		return false
	default:
		return true
	}
}

type botWalkRect struct {
	MinX int
	MaxX int
	MinY int
	MaxY int
}

type botAreaGeometry struct {
	Rects       []botWalkRect
	StoreX      int16
	StoreY      int16
	HasStorePos bool
}

type botManagedActor struct {
	CharID       uint16
	AccountID    string
	Slot         int
	Name         string
	Job          byte
	GrowType     byte
	Level        byte
	ProfileIndex int
	IsDisjoint   bool
	IsMarket     bool
	IsOfflineAlt bool
	HubIndex     int
	TownID       byte
	AreaID       byte
	ChannelID    int
	PosX         uint16
	PosY         uint16
	Direction    byte
	Session      *gameSession
	StoreLabel   string
}

type botSocialMemoryEntry struct {
	Summary   string
	Recent    []string
	UpdatedAt time.Time
}

type botPlayerRuntimePrefs struct {
	IntrusionEnabled bool
	SquadSyncEnabled bool
	LastIntrusionAt  time.Time
	LastInvitePackAt time.Time
	PVPRating        int
	PVPWins          int
}

type botEcosystemRuntime struct {
	service *Service
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu              sync.Mutex
	ready           bool
	primaryChannel  channelcatalog.Channel
	areaGeometries  map[[2]byte]botAreaGeometry
	townBots        map[uint16]*botManagedActor
	disjointBots    map[uint16]*botManagedActor
	marketBots      []*botManagedActor
	offlineClones   map[uint16]*botManagedActor
	socialMemory    map[string]*botSocialMemoryEntry // key: playerCharID->botCharID
	areaReplyNextAt map[[3]int]time.Time
	playerPrefs     map[uint16]*botPlayerRuntimePrefs

	// Dynamic 90JP npc_market price multiplier in basis points (10000 = 1.0x, 6500..14500)
	marketPriceBps         map[uint32]int64
	cachedWardrobe         map[byte]botPVFJobWardrobe
	scammerRound           int
	stashedPartyCompanions map[uint16]*botStashedPartyGroup
	botCompanionRunSeq     atomic.Uint32
}

func (s *Service) startBotEcosystem(ctx context.Context) {
	if s == nil || !botEcosystemEnabled() {
		return
	}
	s.botEcosystemMu.Lock()
	if s.botEcosystem != nil {
		s.botEcosystemMu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	rt := &botEcosystemRuntime{
		service:         s,
		ctx:             runCtx,
		cancel:          cancel,
		areaGeometries:  make(map[[2]byte]botAreaGeometry),
		townBots:        make(map[uint16]*botManagedActor),
		disjointBots:    make(map[uint16]*botManagedActor),
		offlineClones:   make(map[uint16]*botManagedActor),
		socialMemory:    make(map[string]*botSocialMemoryEntry),
		areaReplyNextAt: make(map[[3]int]time.Time),
		playerPrefs:            make(map[uint16]*botPlayerRuntimePrefs),
		marketPriceBps:         make(map[uint32]int64),
		stashedPartyCompanions: make(map[uint16]*botStashedPartyGroup),
	}
	for _, item := range bot90CNMarketCatalog {
		rt.marketPriceBps[item.ItemID] = 10000
	}
	s.botEcosystem = rt
	s.botEcosystemMu.Unlock()

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		defer recoverBotGoroutine(s, "ecosystem-main-loop")
		rt.run()
	}()
}

func recoverBotGoroutine(s *Service, tag string) {
	if r := recover(); r != nil {
		if s != nil {
			s.logWarn("bot-ecosystem-goroutine-panic-recovered", "tag", tag, "panic", fmt.Sprint(r))
		}
	}
}

func (s *Service) stopBotEcosystem() {
	if s == nil {
		return
	}
	s.botEcosystemMu.Lock()
	rt := s.botEcosystem
	s.botEcosystem = nil
	s.botEcosystemMu.Unlock()
	if rt == nil {
		return
	}
	rt.cancel()
	rt.wg.Wait()
	rt.teardownAllVirtualSessions()
}

func (s *Service) activeBotEcosystem() *botEcosystemRuntime {
	if s == nil {
		return nil
	}
	s.botEcosystemMu.Lock()
	rt := s.botEcosystem
	s.botEcosystemMu.Unlock()
	return rt
}

func (rt *botEcosystemRuntime) teardownAllVirtualSessions() {
	s := rt.service
	if s == nil {
		return
	}
	rt.mu.Lock()
	var ids []uint16
	var sessions []*gameSession
	for id, b := range rt.townBots {
		ids = append(ids, id)
		sessions = append(sessions, b.Session)
	}
	for id, b := range rt.disjointBots {
		ids = append(ids, id)
		sessions = append(sessions, b.Session)
	}
	for id, b := range rt.offlineClones {
		ids = append(ids, id)
		sessions = append(sessions, b.Session)
	}
	rt.mu.Unlock()

	for i, id := range ids {
		sess := sessions[i]
		if sess != nil {
			s.closeCurrentExpertJobStoreSession(sess, false)
		}
		if s.onlinePlayers != nil {
			s.onlinePlayers.LeaveArea(id)
		}
		s.mu.Lock()
		if cur := s.gameSessions[id]; cur != nil && cur.isVirtualBot {
			delete(s.gameSessions, id)
		}
		s.mu.Unlock()
	}
}

// evictVirtualBotForHumanLogin is invoked at the very start of bindGameSessionCharacter
// so an offline real-player / Adventure Squad town clone yields its character slot
// instantaneously before any real player connection binds it.
func (s *Service) evictVirtualBotForHumanLogin(accountID string, charID uint16) {
	if s == nil || charID == 0 {
		return
	}
	rt := s.activeBotEcosystem()
	if rt != nil {
		rt.mu.Lock()
		if clone, ok := rt.offlineClones[charID]; ok {
			delete(rt.offlineClones, charID)
			rt.mu.Unlock()
			if clone.Session != nil {
				s.closeCurrentExpertJobStoreSession(clone.Session, true)
			}
			if s.onlinePlayers != nil {
				s.onlinePlayers.LeaveArea(charID)
			}
		} else {
			rt.mu.Unlock()
		}
	}
	s.mu.Lock()
	if existing := s.gameSessions[charID]; existing != nil && existing.isVirtualBot {
		delete(s.gameSessions, charID)
	}
	s.mu.Unlock()
	if s.onlinePlayers != nil {
		if info, ok := s.onlinePlayers.PlayerForCharacter(charID); ok && info.Session != nil && info.Session.isVirtualBot {
			s.onlinePlayers.LeaveArea(charID)
		}
	}
}

func (s *Service) hasLiveHumanCharacter(charID uint16) bool {
	if s == nil || charID == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess := s.gameSessions[charID]; sess != nil && !sess.isVirtualBot {
		return true
	}
	for _, live := range s.liveGameSessions {
		if live != nil && !live.isVirtualBot && live.selectedCharacterID == charID {
			return true
		}
	}
	return false
}

func (rt *botEcosystemRuntime) pickDefaultNormalChannel() (channelcatalog.Channel, bool) {
	s := rt.service
	if s == nil {
		return channelcatalog.Channel{}, false
	}
	s.mu.Lock()
	cat := s.catalog
	s.mu.Unlock()
	if cat == nil {
		return channelcatalog.Channel{}, false
	}
	channels := cat.Channels()
	for _, ch := range channels {
		if !isPVPChannel(ch) && ch.Type == 11 && ch.ID >= 10 && ch.ID < 200 {
			return ch, true
		}
	}
	for _, ch := range channels {
		if !isPVPChannel(ch) && ch.Type != 8 && ch.Type != 36 && ch.ID > 0 && ch.ID < 250 {
			return ch, true
		}
	}
	if len(channels) > 0 {
		return channels[0], true
	}
	return channelcatalog.Channel{}, false
}

func (rt *botEcosystemRuntime) activeHumanNormalChannel() (channelcatalog.Channel, bool) {
	s := rt.service
	if s == nil {
		return rt.primaryChannel, rt.primaryChannel.ID != 0
	}
	counts := make(map[int]int)
	var sample map[int]channelcatalog.Channel
	sample = make(map[int]channelcatalog.Channel)
	for _, snap := range s.onlineGameSessionCharacterSnapshots() {
		if snap.session == nil || snap.session.isVirtualBot || snap.session.conn == nil {
			continue
		}
		ch := snap.session.channel
		if ch.ID <= 0 || isPVPChannel(ch) {
			continue
		}
		counts[ch.ID]++
		sample[ch.ID] = ch
	}
	bestID, bestCnt := 0, 0
	for id, c := range counts {
		if c > bestCnt || (c == bestCnt && (bestID == 0 || id < bestID)) {
			bestID, bestCnt = id, c
		}
	}
	if bestID != 0 {
		return sample[bestID], true
	}
	return rt.primaryChannel, rt.primaryChannel.ID != 0
}

func (rt *botEcosystemRuntime) resolveAreaGeometries() {
	s := rt.service
	catalog, err := s.currentPVFItemCatalog()
	var pvfSource dnfpvf.Source
	if err == nil && catalog != nil {
		pvfSource = catalog.source
	}
	for _, hub := range bot90CNPrimaryHubs {
		key := [2]byte{hub.TownID, hub.AreaID}
		geom := botAreaGeometry{
			Rects: []botWalkRect{{MinX: 380, MaxX: 980, MinY: 215, MaxY: 280}},
		}
		area, found := s.townArea(int64(hub.TownID), int64(hub.AreaID))
		if found && pvfSource != nil && strings.TrimSpace(area.MapPath) != "" {
			if m, loadErr := worldmap.LoadTownPlacementMap(pvfSource, area.MapPath); loadErr == nil {
				var rects []botWalkRect
				for i := 0; i+3 < len(m.VirtualMovableArea); i += 4 {
					rx, ry, rw, rh := int(m.VirtualMovableArea[i]), int(m.VirtualMovableArea[i+1]), int(m.VirtualMovableArea[i+2]), int(m.VirtualMovableArea[i+3])
					if rw >= 60 && rh >= 12 && rx >= 20 && ry >= 40 {
						minX := rx + 20
						maxX := rx + rw - 20
						if maxX <= minX {
							minX, maxX = rx, rx+rw
						}
						minY := ry + 6
						maxY := ry + rh - 6
						if maxY <= minY {
							minY, maxY = ry, ry+rh
						}
						rects = append(rects, botWalkRect{MinX: minX, MaxX: maxX, MinY: minY, MaxY: maxY})
					}
				}
				if len(rects) > 0 {
					geom.Rects = rects
				}
				// Find a deterministic 100%-valid ExpertJobStore spot using ValidateStorePlacement.
				for _, r := range geom.Rects {
					midY := (r.MinY + r.MaxY) / 2
					for x := r.MinX + 40; x <= r.MaxX-40; x += 25 {
						for _, dy := range []int{0, 12, -12, 22, -22} {
							cy := midY + dy
							if cy < r.MinY || cy > r.MaxY {
								continue
							}
							if dnfexpertjob.ValidateStorePlacement(m, int64(x), int64(cy)) == nil {
								geom.StoreX = int16(x)
								geom.StoreY = int16(cy)
								geom.HasStorePos = true
								break
							}
						}
						if geom.HasStorePos {
							break
						}
					}
					if geom.HasStorePos {
						break
					}
				}
			}
		}
		rt.areaGeometries[key] = geom
	}
}

func (rt *botEcosystemRuntime) randomPointInArea(townID, areaID byte) (uint16, uint16) {
	geom, ok := rt.areaGeometries[[2]byte{townID, areaID}]
	if !ok || len(geom.Rects) == 0 {
		return uint16(420 + rand.IntN(480)), uint16(220 + rand.IntN(50))
	}
	r := geom.Rects[rand.IntN(len(geom.Rects))]
	x := r.MinX
	if r.MaxX > r.MinX {
		x += rand.IntN(r.MaxX - r.MinX + 1)
	}
	y := r.MinY
	if r.MaxY > r.MinY {
		y += rand.IntN(r.MaxY - r.MinY + 1)
	}
	if x < 60 {
		x = 60
	}
	if y < 60 {
		y = 60
	}
	return uint16(x), uint16(y)
}

type botPVFJobWardrobe struct {
	Weapons []initialEquipmentEntry
	Avatars map[int16][]int64 // actor slot 0..10 -> valid item IDs
}

var (
	reBotEquipRarity  = regexp.MustCompile(`\[rarity\]\s*(\d+)`)
	reBotEquipMinLv   = regexp.MustCompile(`\[minimum level\]\s*(\d+)`)
	reBotEquipType    = regexp.MustCompile(`\[equipment type\]\s*` + "`" + `([^` + "`" + `]+)` + "`")
	reBotUsableJob    = regexp.MustCompile(`(?s)\[usable job\](.*?)\[/usable job\]`)
	reBotItemCategory = regexp.MustCompile(`\[item category\]\s*` + "`" + `([^` + "`" + `]+)` + "`")
)

func (rt *botEcosystemRuntime) loadBotPVFWardrobe() (map[byte]botPVFJobWardrobe, map[byte][]initialEquipmentEntry, bool) {
	s := rt.service
	s.initialEquipmentMu.Lock()
	source, err := s.initialEquipmentArchiveLocked()
	s.initialEquipmentMu.Unlock()
	if err != nil || source == nil {
		return nil, nil, false
	}
	starters, _ := parseInitialCharacterEquipmentAllFromSource(source)

	// Map job byte -> PVF job tag (e.g. "[swordman]", "[at priest]")
	jobTags := make(map[byte]string)
	tagToJobs := make(map[string][]byte)
	if charListTxt, readErr := source.ReadText(initialEquipmentCharacterList); readErr == nil {
		if doc, parseErr := dnfpvf.Parse(initialEquipmentCharacterList, charListTxt); parseErr == nil {
			for _, entry := range dnfpvf.ParseList(doc) {
				if entry.ID < 0 || entry.ID > 0xff {
					continue
				}
				if ctxt, _, cerr := readInitialPVFText(source, initialPVFPath("character", entry.Path), entry.Path); cerr == nil {
					tag := strings.ToLower(strings.TrimSpace(initialEquipmentJobTag(ctxt)))
					if tag != "" {
						job := byte(entry.ID)
						jobTags[job] = tag
						tagToJobs[tag] = append(tagToJobs[tag], job)
					}
				}
			}
		}
	}

	wardrobe := make(map[byte]botPVFJobWardrobe)
	for job := range jobTags {
		wardrobe[job] = botPVFJobWardrobe{Avatars: make(map[int16][]int64)}
	}
	equipmentPaths, err := initialEquipmentPathMap(source)
	if err != nil || len(equipmentPaths) == 0 {
		return wardrobe, starters, false
	}

	// Prioritize Nuannuan 115 / Dragon Robes (avatar115/* + 333300000..333300096 custom auras)
	// before falling back to vanilla /avatar/ & /at_avatar/ items, plus Lv.80-90 Epic Weapons.
	var dragonIDs, nuannuanIDs, standardIDs []int64
	hasNuannuan := false
	for id, p := range equipmentPaths {
		lp := strings.ToLower(p)
		if strings.HasPrefix(lp, "avatar115/") {
			hasNuannuan = true
			if strings.Contains(lp, "/partset/") || id >= 1600000000 {
				continue // skip partset definitions and shop-preview dummy pieces
			}
			if id >= 1300000000 && id < 1400000000 {
				dragonIDs = append(dragonIDs, id)
			} else {
				nuannuanIDs = append(nuannuanIDs, id)
			}
			continue
		}
		if id >= 333300000 && id <= 333300096 {
			dragonIDs = append(dragonIDs, id)
			continue
		}
		if strings.Contains(lp, "/weapon/") || strings.Contains(lp, "/avatar/") || strings.Contains(lp, "/at_avatar/") {
			standardIDs = append(standardIDs, id)
		}
	}
	sort.Slice(dragonIDs, func(i, j int) bool { return dragonIDs[i] < dragonIDs[j] })
	sort.Slice(nuannuanIDs, func(i, j int) bool { return nuannuanIDs[i] < nuannuanIDs[j] })
	sort.Slice(standardIDs, func(i, j int) bool { return standardIDs[i] < standardIDs[j] })

	var scanOrder []int64
	scanOrder = append(scanOrder, dragonIDs...)
	nnStep := max(1, len(nuannuanIDs)/6000)
	for i := 0; i < len(nuannuanIDs); i += nnStep {
		scanOrder = append(scanOrder, nuannuanIDs[i])
	}
	stdStep := max(1, len(standardIDs)/14000)
	for i := 0; i < len(standardIDs); i += stdStep {
		scanOrder = append(scanOrder, standardIDs[i])
	}

	const maxAvatarsPerSlot = 16
	for _, itemID := range scanOrder {
		pvfPath := equipmentPaths[itemID]
		lp := strings.ToLower(pvfPath)
		isWeaponCandidate := strings.Contains(lp, "/weapon/")
		isAvatarCandidate := strings.HasPrefix(lp, "avatar115/") || strings.Contains(lp, "/avatar/") || strings.Contains(lp, "/at_avatar/")
		if !isWeaponCandidate && !isAvatarCandidate {
			continue
		}
		txt, _, readErr := readInitialPVFText(source, initialPVFPath("equipment", pvfPath), pvfPath)
		if readErr != nil || strings.Contains(txt, "[usable period]") || strings.Contains(txt, "[expiration date]") {
			continue
		}
		if cm := reBotItemCategory.FindStringSubmatch(txt); len(cm) > 1 && strings.Contains(strings.ToLower(cm[1]), "clear avatar") {
			continue // skip transparent clone avatars so direct mode0 sprite IDs always render
		}
		tm := reBotEquipType.FindStringSubmatch(txt)
		if len(tm) < 2 {
			continue
		}
		rule, ok := currentEquipmentPlacementRuleForPVFType(tm[1])
		if !ok {
			continue
		}
		jm := reBotUsableJob.FindStringSubmatch(txt)
		if len(jm) < 2 {
			continue
		}
		usableBlk := strings.ToLower(jm[1])

		if isWeaponCandidate && rule.pvfType == "[weapon]" {
			rm := reBotEquipRarity.FindStringSubmatch(txt)
			lm := reBotEquipMinLv.FindStringSubmatch(txt)
			if len(rm) < 2 || rm[1] != "4" || len(lm) < 2 {
				continue
			}
			minLv, _ := strconv.Atoi(lm[1])
			if minLv < 80 || minLv > 90 {
				continue
			}
			for tag, jobs := range tagToJobs {
				if !strings.Contains(usableBlk, tag) {
					continue
				}
				for _, job := range jobs {
					w := wardrobe[job]
					if len(w.Weapons) >= 8 {
						continue
					}
					dur, eqType, resolvedPath, layers, metaErr := initialEquipmentMetadata(source, equipmentPaths, itemID, jobTags[job])
					if metaErr != nil || len(layers) == 0 {
						continue
					}
					w.Weapons = append(w.Weapons, initialEquipmentEntry{
						Slot:        11, // pvf_create_equipment_list weapon slot -> projects to actorSlot 12
						ItemID:      itemID,
						Durability:  dur,
						EquipType:   eqType,
						PVFPath:     resolvedPath,
						RawEntry:    buildInitialEquipmentRawEntry(11, itemID, dur),
						ModelLayers: layers,
					})
					wardrobe[job] = w
				}
			}
		} else if isAvatarCandidate && rule.class == currentEquipmentPlacementClassAvatar && rule.targetSlot >= 0 && rule.targetSlot <= 9 {
			allJob := strings.Contains(usableBlk, "[all]")
			for tag, jobs := range tagToJobs {
				if !allJob && !strings.Contains(usableBlk, tag) {
					continue
				}
				for _, job := range jobs {
					w := wardrobe[job]
					if len(w.Avatars[rule.targetSlot]) >= maxAvatarsPerSlot {
						continue
					}
					w.Avatars[rule.targetSlot] = append(w.Avatars[rule.targetSlot], itemID)
					wardrobe[job] = w
				}
			}
		}
	}
	return wardrobe, starters, hasNuannuan
}

func buildBotAvatarEquipmentEntry(slot int16, itemID int64) dnfrepo.EquipmentEntry {
	var writer packetWriter
	writer.writeByte(byte(slot))
	writer.writeUint32(uint32(itemID))
	writer.writeUint32(initialEquipmentCreateValue)
	writer.writeByte(0)
	writer.writeUint16(0)
	writer.writeZero(30)
	return dnfrepo.EquipmentEntry{
		SlotIndex: slot,
		ItemID:    itemID,
		RawEntry:  writer.bytes(),
		Extra: map[string]string{
			"is_avatar":                "1",
			"actor_slot":               strconv.Itoa(int(slot)),
			"current_exe_create_value": strconv.FormatUint(initialEquipmentCreateValue, 10),
		},
	}
}

func (rt *botEcosystemRuntime) ensureBotAccountsAndCharacters(ctx context.Context) error {
	s := rt.service
	repos, ok := s.repositoryGroup()
	if !ok || repos.Character == nil || repos.Inventory == nil {
		return fmt.Errorf("bot ecosystem repositories unavailable")
	}
	now := s.gameplayNow()
	wardrobe, starters, hasNuannuan := rt.loadBotPVFWardrobe()
	rt.mu.Lock()
	rt.cachedWardrobe = wardrobe
	rt.mu.Unlock()
	targetWardrobeGen := int64(1)
	if hasNuannuan {
		targetWardrobeGen = 2
	}

	// Resolve max Disjointer level & endurance (90JP/90CN Lv.11 = 700 endurance).
	disjointGrade := 11
	disjointEndurance := int64(700)
	disjointExp := int64(50000)
	if jobCat, err := s.currentExpertJobCatalog(); err == nil && jobCat != nil {
		if cfg, ok := jobCat.Disjointer(); ok {
			for g := 15; g >= 1; g-- {
				if rule, ruleOK := cfg.RepairRule(g); ruleOK {
					disjointGrade = g
					if rule.MaxEndurance > 0 {
						disjointEndurance = rule.MaxEndurance
					}
					break
				}
			}
		}
	}

	seedOne := func(actor *botManagedActor) error {
		charIDStr := strconv.FormatUint(uint64(actor.CharID), 10)
		existing, found, err := repos.Character.Load(ctx, charIDStr)
		if err != nil {
			return err
		}
		needsWardrobeUpgrade := !found || existing.Stats == nil || existing.Stats["bot_wardrobe_gen"] < targetWardrobeGen
		if found && !needsWardrobeUpgrade && existing.AccountID == actor.AccountID && existing.Slot == actor.Slot && existing.Name == actor.Name {
			if actor.IsDisjoint && existing.Stats != nil && existing.Stats[currentExpertJobMachineEnduranceStat] < disjointEndurance {
				updated := dnfrepo.CloneCharacter(existing)
				updated.Stats[currentExpertJobMachineGradeStat] = int64(disjointGrade)
				updated.Stats[currentExpertJobMachineEnduranceStat] = disjointEndurance
				updated.UpdatedAt = now
				_ = dnfrepo.SaveCharacterFields(ctx, repos.Character, updated, dnfrepo.CharacterFieldStats)
			}
			return nil
		}
		stats := defaultCreatedCharacterStats(0)
		if found && existing.Stats != nil {
			for k, v := range existing.Stats {
				stats[k] = v
			}
		}
		stats["bot_wardrobe_gen"] = targetWardrobeGen
		stats["grow_type"] = int64(actor.GrowType)
		stats["town_id"] = int64(actor.TownID)
		stats["area_id"] = int64(actor.AreaID)
		stats["pos_x"] = int64(actor.PosX)
		stats["pos_y"] = int64(actor.PosY)
		stats["direction"] = int64(actor.Direction)
		stats["area_state"] = 3
		stats["user_state_bits"] = 3
		stats["tutorial_completed"] = 1
		stats["server_group_id"] = 0
		if actor.IsMarket {
			stats["gold"] = 1_800_000_000
		} else if stats["gold"] < 50_000_000 {
			stats["gold"] = 50_000_000
		}
		if actor.IsDisjoint {
			stats["expert_job_type"] = int64(dnfexpertjob.DisjointerType)
			stats["expert_job_exp"] = disjointExp
			stats[currentExpertJobMachineGradeStat] = int64(disjointGrade)
			stats[currentExpertJobMachineEnduranceStat] = disjointEndurance
		}

		rec := dnfrepo.CharacterRecord{
			CharacterID: charIDStr,
			AccountID:   actor.AccountID,
			Slot:        actor.Slot,
			Name:        actor.Name,
			Job:         strconv.Itoa(int(actor.Job)),
			Level:       int(actor.Level),
			Stats:       stats,
			Location: dnfrepo.CharacterLocation{
				ChannelID: actor.ChannelID,
				TownID:    int64(actor.TownID),
			},
			Roster:    defaultNoPackCharacterRoster(int(actor.CharID)),
			CreatedAt: now,
			UpdatedAt: now,
		}
		if found && !existing.CreatedAt.IsZero() {
			rec.CreatedAt = existing.CreatedAt
		}

		// Seed PVF-verified equipment & avatars (and upgrade wardrobe when Nuannuan 115 PVF arrives).
		if repos.Equipment != nil {
			eqFound := false
			if !needsWardrobeUpgrade {
				if _, okEq, eqErr := repos.Equipment.Load(ctx, charIDStr); eqErr == nil && okEq {
					eqFound = true
				}
			}
			if !eqFound {
				var entries []initialEquipmentEntry
				if baseEntries := starters[actor.Job]; len(baseEntries) > 0 {
					for _, e := range baseEntries {
						if e.Slot != 11 {
							entries = append(entries, e)
						}
					}
				}
				if w, okW := wardrobe[actor.Job]; okW && len(w.Weapons) > 0 {
					pick := w.Weapons[int(actor.CharID)%len(w.Weapons)]
					entries = append(entries, pick)
				} else if baseEntries := starters[actor.Job]; len(baseEntries) > 0 {
					entries = append(entries, baseEntries[0])
				}
				eqRec := initialEquipmentRecord(charIDStr, entries, now)
				if w, okW := wardrobe[actor.Job]; okW {
					variant := int(actor.CharID)
					for slot := int16(0); slot <= 9; slot++ {
						if slot == 9 && variant%3 == 0 {
							continue // 2/3 of bots wear glowing Auras, 1/3 stay clean for natural town variety
						}
						if opts := w.Avatars[slot]; len(opts) > 0 {
							itemID := opts[variant%len(opts)]
							eqRec.Entries["avatar_"+strconv.Itoa(int(slot))] = buildBotAvatarEquipmentEntry(slot, itemID)
						}
					}
				}
				_ = repos.Equipment.Save(ctx, eqRec)
			}
			s.attachEquipmentSummary(ctx, repos, &rec)
		}

		if err := repos.Character.Save(ctx, rec); err != nil {
			return err
		}
		if _, invFound, invErr := repos.Inventory.Load(ctx, charIDStr); invErr == nil && !invFound {
			_ = repos.Inventory.Save(ctx, dnfrepo.InventoryRecord{
				CharacterID: charIDStr,
				Slots:       map[string]dnfrepo.ItemStack{},
				UpdatedAt:   now,
			})
		}
		return nil
	}

	var allPlanned []*botManagedActor
	accountNames := make(map[string]string)

	// 1. Plan Town Wandering Bots across all primary hubs (sharded 16 slots per virtual account)
	nameIdx := 0
	nextTownID := botCharIDBase
	townSeq := 0
	for hubIdx, hub := range bot90CNPrimaryHubs {
		count := hub.BotCount
		if testing.Testing() && count > 2 {
			count = 2
		}
		for i := 0; i < count && nameIdx < len(botNostalgicNames); i++ {
			profIdx := (nameIdx + hubIdx) % len(bot90CNProfessions)
			prof := bot90CNProfessions[profIdx]
			px, py := rt.randomPointInArea(hub.TownID, hub.AreaID)
			dir := byte(5)
			if i%2 == 1 {
				dir = 4
			}
			lv := byte(90)
			if hub.TownID == 38 && i%3 == 0 {
				lv = byte(85 + (i % 6))
			}
			accID := fmt.Sprintf("%s%02d", botPoolAccountID, townSeq/16)
			accountNames[accID] = "阿拉德冒险团"
			bot := &botManagedActor{
				CharID:       nextTownID,
				AccountID:    accID,
				Slot:         townSeq % 16,
				Name:         botNostalgicNames[nameIdx],
				Job:          prof.Job,
				GrowType:     prof.GrowType,
				Level:        lv,
				ProfileIndex: profIdx,
				HubIndex:     hubIdx,
				TownID:       hub.TownID,
				AreaID:       hub.AreaID,
				ChannelID:    rt.primaryChannel.ID,
				PosX:         px,
				PosY:         py,
				Direction:    dir,
			}
			nextTownID++
			nameIdx++
			townSeq++
			allPlanned = append(allPlanned, bot)
		}
	}

	// 2. Plan Lv.11 (700 Endurance) Public Free Disassembler Bots at Dungeon Gates & Hubs
	nextDisjointID := botDisjointCharIDBase
	disjointSeq := 0
	for hubIdx, hub := range bot90CNPrimaryHubs {
		if !hub.HasDisjoint {
			continue
		}
		geom := rt.areaGeometries[[2]byte{hub.TownID, hub.AreaID}]
		if !geom.HasStorePos {
			continue
		}
		profIdx := hubIdx % len(bot90CNProfessions)
		prof := bot90CNProfessions[profIdx]
		name := fmt.Sprintf("满级分解%02d号", int(nextDisjointID-botDisjointCharIDBase+1))
		accID := fmt.Sprintf("%s%02d", botDisjointAccountID, disjointSeq/16)
		accountNames[accID] = "副职业协会"
		bot := &botManagedActor{
			CharID:       nextDisjointID,
			AccountID:    accID,
			Slot:         disjointSeq % 16,
			Name:         name,
			Job:          prof.Job,
			GrowType:     prof.GrowType,
			Level:        90,
			ProfileIndex: profIdx,
			IsDisjoint:   true,
			HubIndex:     hubIdx,
			TownID:       hub.TownID,
			AreaID:       hub.AreaID,
			ChannelID:    rt.primaryChannel.ID,
			PosX:         uint16(geom.StoreX),
			PosY:         uint16(geom.StoreY),
			Direction:    5,
			StoreLabel:   hub.DisjointLabel,
		}
		nextDisjointID++
		disjointSeq++
		allPlanned = append(allPlanned, bot)
		if testing.Testing() && disjointSeq >= 2 {
			break
		}
	}

	// 3. Plan Dedicated Market Merchants (for Dual-Engine Smart Auction & Quitting Flash Sale)
	merchantNames := []string{"阿拉德商盟", "赫顿总商会", "魔界物资官", "深渊材料商", "卢克后勤处", "凯丽碎心人", "老玩家清仓", "西海岸百货"}
	for i, mname := range merchantNames {
		prof := bot90CNProfessions[i%len(bot90CNProfessions)]
		accID := fmt.Sprintf("%s%02d", botMarketAccountID, i/16)
		accountNames[accID] = "阿拉德商会"
		bot := &botManagedActor{
			CharID:       botMarketCharIDBase + uint16(i),
			AccountID:    accID,
			Slot:         i % 16,
			Name:         mname,
			Job:          prof.Job,
			GrowType:     prof.GrowType,
			Level:        90,
			ProfileIndex: i % len(bot90CNProfessions),
			IsMarket:     true,
			TownID:       39,
			AreaID:       0,
			ChannelID:    rt.primaryChannel.ID,
			PosX:         520,
			PosY:         235,
			Direction:    5,
		}
		allPlanned = append(allPlanned, bot)
		if testing.Testing() && i >= 1 {
			break
		}
	}

	if repos.Account != nil {
		for accID, rep := range accountNames {
			if _, found, err := repos.Account.Load(ctx, accID); err == nil && !found {
				_ = repos.Account.Save(ctx, dnfrepo.AccountRecord{
					AccountID:            accID,
					State:                "active",
					RepresentAccountName: rep,
					Metadata:             map[string]string{"bot_pool": "1"},
					CreatedAt:            now,
					UpdatedAt:            now,
				})
			}
		}
	}

	var seedMu sync.Mutex
	var seedWG sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, planned := range allPlanned {
		bot := planned
		seedWG.Add(1)
		sem <- struct{}{}
		go func() {
			defer seedWG.Done()
			defer func() { <-sem }()
			defer recoverBotGoroutine(s, "seed-actor")
			if err := seedOne(bot); err != nil {
				s.logWarn("bot-ecosystem-seed-actor-failed", "char_id", bot.CharID, "name", bot.Name, "error", err)
				return
			}
			seedMu.Lock()
			if bot.IsDisjoint {
				rt.disjointBots[bot.CharID] = bot
			} else if bot.IsMarket {
				rt.marketBots = append(rt.marketBots, bot)
			} else {
				rt.townBots[bot.CharID] = bot
			}
			seedMu.Unlock()
		}()
	}
	seedWG.Wait()
	return nil
}

func (rt *botEcosystemRuntime) mountVirtualBotInTown(bot *botManagedActor, ch channelcatalog.Channel) {
	s := rt.service
	if s == nil || s.onlinePlayers == nil || bot == nil || ch.ID <= 0 {
		return
	}
	ownerByte := byte(1)
	if ch.ID > 0 && ch.ID <= 255 {
		ownerByte = byte(ch.ID)
	}
	sess := &gameSession{
		isVirtualBot:                    true,
		connID:                          fmt.Sprintf("virtual-bot-%d-ch%d", bot.CharID, ch.ID),
		accountID:                       bot.AccountID,
		accountFromToken:                true,
		loginPacketSeen:                 true,
		channel:                         ch,
		residentChannel:                 ch,
		connectionTownActorOwnerChannel: ownerByte,
		townActorOwnerChannel:           ownerByte,
		selectedCharacterID:             bot.CharID,
		townSceneReadyCharacterID:       bot.CharID,
		launcherCharacterID:             bot.CharID,
		launcherCharacterName:           bot.Name,
	}
	sess.townPositionSnapshot = currentTownPositionSnapshot{
		CharacterID:     bot.CharID,
		TownID:          bot.TownID,
		AreaID:          bot.AreaID,
		PositionX:       bot.PosX,
		PositionY:       bot.PosY,
		MovementCode:    bot.Direction,
		OpaqueScaledU16: 120,
		PositionValid:   true,
	}

	s.mu.Lock()
	if s.gameSessions == nil {
		s.gameSessions = make(map[uint16]*gameSession)
	}
	// Never overwrite a real human session!
	if cur := s.gameSessions[bot.CharID]; cur != nil && !cur.isVirtualBot {
		s.mu.Unlock()
		return
	}
	s.allocateGameSessionCharacterGenerationLocked(sess, s.gameSessions[bot.CharID])
	s.gameSessions[bot.CharID] = sess
	s.mu.Unlock()

	bot.ChannelID = ch.ID
	bot.Session = sess
	info := &onlinePlayerInfo{
		CharacterID: bot.CharID,
		AccountID:   bot.AccountID,
		Name:        bot.Name,
		Job:         bot.Job,
		GrowType:    bot.GrowType,
		Level:       bot.Level,
		TownID:      bot.TownID,
		AreaID:      bot.AreaID,
		Instance:    0,
		ChannelID:   ch.ID,
		PositionX:   bot.PosX,
		PositionY:   bot.PosY,
		Direction:   bot.Direction,
		AreaState:   3,
		MotionState: 120,
		Session:     sess,
	}
	others := s.onlinePlayers.EnterArea(info)
	s.broadcastTownPlayerEnter(info, others)

	if bot.IsDisjoint {
		rt.openBotPublicDisassemblerStore(bot)
	}
}

func (rt *botEcosystemRuntime) openBotPublicDisassemblerStore(bot *botManagedActor) {
	s := rt.service
	if s == nil || bot == nil || bot.Session == nil {
		return
	}
	label := bot.StoreLabel
	if label == "" {
		label = "11级免费公共分解机"
	}
	req := currentExpertJobStoreCreateRequest{
		Kind:             currentExpertJobDisjointStoreKind,
		Name:             rosterNameBytes(label),
		Cost:             0, // Free public service for all players!
		PositionX:        int16(bot.PosX),
		PositionY:        int16(bot.PosY),
		OpaqueObjectLink: 0xffff,
	}
	s.expertJobStoreOpMu.Lock()
	store, err := s.createCurrentExpertJobStore(bot.Session, req)
	s.expertJobStoreOpMu.Unlock()
	if err != nil || store == nil {
		return
	}
	s.broadcastCurrentExpertJobStoreCreate(store, buildCurrentExpertJobStoreCreateNotification(store), "bot_public_disassembler_init")
}

func (rt *botEcosystemRuntime) refillBotDisassemblerEndurance(ctx context.Context) {
	s := rt.service
	repos, ok := s.repositoryGroup()
	if !ok || repos.Character == nil {
		return
	}
	targetEndurance := int64(700)
	if jobCat, err := s.currentExpertJobCatalog(); err == nil && jobCat != nil {
		if cfg, cfgOK := jobCat.Disjointer(); cfgOK {
			for g := 15; g >= 1; g-- {
				if rule, rOK := cfg.RepairRule(g); rOK && rule.MaxEndurance > 0 {
					targetEndurance = rule.MaxEndurance
					break
				}
			}
		}
	}

	rt.mu.Lock()
	disjoints := make([]*botManagedActor, 0, len(rt.disjointBots))
	for _, b := range rt.disjointBots {
		disjoints = append(disjoints, b)
	}
	rt.mu.Unlock()

	s.expertJobStoreOpMu.Lock()
	defer s.expertJobStoreOpMu.Unlock()
	for _, b := range disjoints {
		s.expertJobStoreMu.Lock()
		store := s.expertJobStores[b.CharID]
		needRefill := store != nil && store.Endurance < targetEndurance/2
		s.expertJobStoreMu.Unlock()
		if !needRefill {
			continue
		}
		idStr := strconv.FormatUint(uint64(b.CharID), 10)
		ch, found, err := repos.Character.Load(ctx, idStr)
		if err != nil || !found {
			continue
		}
		if ch.Stats == nil {
			ch.Stats = make(map[string]int64)
		}
		ch.Stats[currentExpertJobMachineEnduranceStat] = targetEndurance
		if err := dnfrepo.SaveCharacterFields(ctx, repos.Character, ch, dnfrepo.CharacterFieldStats); err == nil {
			s.expertJobStoreMu.Lock()
			if live := s.expertJobStores[b.CharID]; live != nil {
				live.Endurance = targetEndurance
			}
			s.expertJobStoreMu.Unlock()
		}
	}
}

// syncActiveHumanChannel dynamically migrates the bot population & Lv.11 Disassemblers
// onto whichever normal PvE channel real human players are currently playing on.
func (rt *botEcosystemRuntime) syncActiveHumanChannel() {
	ch, ok := rt.activeHumanNormalChannel()
	if !ok || ch.ID <= 0 {
		return
	}
	rt.mu.Lock()
	currentChID := rt.primaryChannel.ID
	if currentChID == ch.ID {
		rt.mu.Unlock()
		return
	}
	rt.primaryChannel = ch
	var all []*botManagedActor
	for _, b := range rt.townBots {
		all = append(all, b)
	}
	for _, b := range rt.disjointBots {
		all = append(all, b)
	}
	for _, b := range rt.offlineClones {
		all = append(all, b)
	}
	rt.mu.Unlock()

	s := rt.service
	for _, b := range all {
		if !b.IsDisjoint && rt.isBotInActiveParty(b.CharID) {
			continue
		}
		if b.Session != nil {
			s.closeCurrentExpertJobStoreSession(b.Session, true)
		}
		if s.onlinePlayers != nil {
			s.onlinePlayers.LeaveArea(b.CharID)
		}
		rt.mountVirtualBotInTown(b, ch)
	}
}

// tickBotWandering moves a natural subset of town bots smoothly within PVF walkable areas.
func (rt *botEcosystemRuntime) tickBotWandering() {
	s := rt.service
	if s == nil || s.onlinePlayers == nil {
		return
	}
	rt.mu.Lock()
	bots := make([]*botManagedActor, 0, len(rt.townBots)+len(rt.offlineClones))
	for _, b := range rt.townBots {
		bots = append(bots, b)
	}
	for _, b := range rt.offlineClones {
		bots = append(bots, b)
	}
	rt.mu.Unlock()
	if len(bots) == 0 {
		return
	}

	// Move ~25% of bots per tick so town streets feel naturally alive rather than synchronized robots.
	for _, b := range bots {
		if b.Session == nil || rand.IntN(4) != 0 || rt.isBotInActiveParty(b.CharID) {
			continue
		}
		tx, ty := rt.randomPointInArea(b.TownID, b.AreaID)
		// Smooth bounded step (60..180 px horizontally, <= 35 px vertically)
		dx := int(tx) - int(b.PosX)
		if dx > 180 {
			dx = 180
		} else if dx < -180 {
			dx = -180
		}
		dy := int(ty) - int(b.PosY)
		if dy > 32 {
			dy = 32
		} else if dy < -32 {
			dy = -32
		}
		nx := uint16(max(60, int(b.PosX)+dx))
		ny := uint16(max(60, int(b.PosY)+dy))
		dir := byte(5)
		if dx < 0 {
			dir = 4
		}
		b.PosX, b.PosY, b.Direction = nx, ny, dir
		b.Session.townMu.Lock()
		b.Session.townPositionSnapshot.PositionX = nx
		b.Session.townPositionSnapshot.PositionY = ny
		b.Session.townPositionSnapshot.MovementCode = dir
		b.Session.townMu.Unlock()

		mover, watchers, count := s.onlinePlayers.updateVisualPosition(b.CharID, b.Session, nx, ny, dir, 120)
		if len(watchers) > 0 {
			s.broadcastTownPlayerMove(&mover, watchers, count)
		}
	}
}

// syncOfflinePlayerTownClones implements 90JP's Adventure Squad (`town_enabled: true`)
// + All-Server Offline Character Town Presence: real players' inactive characters
// stroll in Hendon Myre / Elvengard / Central Park wearing their real gear & avatars.
func (rt *botEcosystemRuntime) syncOfflinePlayerTownClones(ctx context.Context) {
	s := rt.service
	repos, ok := s.repositoryGroup()
	if !ok || repos.Character == nil {
		return
	}
	reader, ok := repos.Character.(dnfrepo.FameCharacterRosterReader)
	if !ok {
		return
	}
	summaries, err := reader.ListActiveFameCharacters(ctx, 128)
	if err != nil {
		return
	}
	ch, chOK := rt.activeHumanNormalChannel()
	if !chOK || ch.ID <= 0 {
		return
	}

	mountedCount := 0
	for _, sum := range summaries {
		if mountedCount >= 48 {
			break
		}
		if dnfrepo.IsVirtualBotAccount(sum.AccountID) || sum.CharacterID == "0" {
			continue
		}
		val, parseErr := strconv.ParseUint(strings.TrimSpace(sum.CharacterID), 10, 16)
		if parseErr != nil || val == 0 || val >= 45000 {
			continue
		}
		cid := uint16(val)
		if s.hasLiveHumanCharacter(cid) {
			rt.mu.Lock()
			_, wasClone := rt.offlineClones[cid]
			delete(rt.offlineClones, cid)
			rt.mu.Unlock()
			if wasClone && s.onlinePlayers != nil {
				s.onlinePlayers.LeaveArea(cid)
			}
			continue
		}
		rt.mu.Lock()
		existing, alreadyMounted := rt.offlineClones[cid]
		rt.mu.Unlock()
		if alreadyMounted && existing != nil && existing.ChannelID == ch.ID {
			mountedCount++
			continue
		}

		fullChar, found, loadErr := repos.Character.Load(ctx, sum.CharacterID)
		if loadErr != nil || !found {
			continue
		}
		townID, areaID := byte(39), byte(0) // Default Hendon Myre Main Street
		if fullChar.Level >= 86 {
			townID, areaID = 31, 1 // Lv.86-90 characters gather in Metro Center Central Park & Hendon
			if cid%2 == 0 {
				townID, areaID = 39, 0
			}
		} else if fullChar.Level < 20 {
			townID, areaID = 38, 0 // Elvengard
		}
		px, py := rt.randomPointInArea(townID, areaID)
		jobNum, _ := strconv.Atoi(strings.TrimSpace(fullChar.Job))
		grow := byte(numericCharacterStatValue(fullChar, "grow_type"))
		clone := &botManagedActor{
			CharID:       cid,
			AccountID:    fullChar.AccountID,
			Name:         fullChar.Name,
			Job:          byte(jobNum),
			GrowType:     grow,
			Level:        byte(max(1, min(90, fullChar.Level))),
			IsOfflineAlt: true,
			TownID:       townID,
			AreaID:       areaID,
			ChannelID:    ch.ID,
			PosX:         px,
			PosY:         py,
			Direction:    5,
		}
		rt.mu.Lock()
		rt.offlineClones[cid] = clone
		rt.mu.Unlock()
		rt.mountVirtualBotInTown(clone, ch)
		mountedCount++
	}
}

func (rt *botEcosystemRuntime) run() {
	ch, ok := rt.pickDefaultNormalChannel()
	if !ok {
		return
	}
	rt.mu.Lock()
	rt.primaryChannel = ch
	rt.mu.Unlock()

	rt.resolveAreaGeometries()

	initCtx, cancel := context.WithTimeout(rt.ctx, 3*time.Minute)
	err := rt.ensureBotAccountsAndCharacters(initCtx)
	cancel()
	if err != nil {
		rt.service.logWarn("bot-ecosystem-seed-failed", "error", err)
		return
	}

	rt.mu.Lock()
	initialBots := make([]*botManagedActor, 0, len(rt.townBots)+len(rt.disjointBots))
	for _, b := range rt.townBots {
		initialBots = append(initialBots, b)
	}
	for _, b := range rt.disjointBots {
		initialBots = append(initialBots, b)
	}
	townCnt := len(rt.townBots)
	disjointCnt := len(rt.disjointBots)
	marketCnt := len(rt.marketBots)
	rt.mu.Unlock()

	for _, b := range initialBots {
		rt.mountVirtualBotInTown(b, ch)
	}
	rt.mu.Lock()
	rt.ready = true
	rt.mu.Unlock()

	rt.service.logInfo("dnfbridge bot ecosystem started (70S2A3 x 90JP fusion)",
		"channel_id", ch.ID,
		"town_bots", townCnt,
		"public_lv11_disassemblers", disjointCnt,
		"market_merchants", marketCnt)

	// Initial market stock & offline Adventure Squad sync
	rt.tickMarketSupplyAndRecycle()
	syncCtx, syncCancel := context.WithTimeout(rt.ctx, 10*time.Second)
	rt.syncOfflinePlayerTownClones(syncCtx)
	syncCancel()

	wanderTicker := time.NewTicker(4 * time.Second)
	partyFollowTicker := time.NewTicker(1500 * time.Millisecond)
	chatterTicker := time.NewTicker(18 * time.Second)
	channelSyncTicker := time.NewTicker(12 * time.Second)
	marketTicker := time.NewTicker(45 * time.Second)
	scammerTicker := time.NewTicker(12 * time.Minute)
	defer func() {
		wanderTicker.Stop()
		partyFollowTicker.Stop()
		chatterTicker.Stop()
		channelSyncTicker.Stop()
		marketTicker.Stop()
		scammerTicker.Stop()
	}()

	tickCount := 0
	for {
		select {
		case <-rt.ctx.Done():
			return
		case <-wanderTicker.C:
			rt.tickBotWandering()
		case <-partyFollowTicker.C:
			rt.tickBotPartyFollow()
		case <-channelSyncTicker.C:
			rt.syncActiveHumanChannel()
			tickCount++
			if tickCount%2 == 0 {
				cctx, ccancel := context.WithTimeout(rt.ctx, 8*time.Second)
				rt.refillBotDisassemblerEndurance(cctx)
				rt.syncOfflinePlayerTownClones(cctx)
				ccancel()
			}
		case <-chatterTicker.C:
			rt.tickAmbientChatter()
		case <-marketTicker.C:
			rt.tickMarketSupplyAndRecycle()
		case <-scammerTicker.C:
			rt.triggerQuittingFlashSaleEvent()
		}
	}
}
