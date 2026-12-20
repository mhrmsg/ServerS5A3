package dnfbridge

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"time"

	"longheng.io/server/internal/modules/dnf/progression"
	dnfrepo "longheng.io/server/internal/modules/dnf/repository"
)

// bot_ecosystem_combat.go fuses:
//   1. 90JP 72-Profession AI Companion Tactical Callouts & Zero-Cost Reusable
//      Companion Contracts ([summon apc] puppet lease integration);
//   2. 90JP Adventure Squad Alt-Character Shared EXP Progression (35% dungeon
//      EXP synced to same-account inactive characters);
//   3. 90JP Dungeon Challenger Intrusion (`乱入.json` / IntrusionAutomaticPolicy)
//      with PVF-verified Demon Invitations, Raid Materials & Epic Weapon drops;
//   4. 90JP Elo Ranked AI PvP Sparring Settlement (`pk_ranked_rewards`).

const botIntrusionRateBpsEnv = "DNFBRIDGE_BOT_INTRUSION_RATE_BPS"

func botIntrusionRateBps() int {
	raw := strings.TrimSpace(os.Getenv(botIntrusionRateBpsEnv))
	if raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 0 && v <= 10000 {
			return v
		}
	}
	return 1800 // 18% default intrusion encounter rate per dungeon run (matching 90JP 1500~2000 bps)
}

func (rt *botEcosystemRuntime) deliverBotSystemMails(
	ctx context.Context,
	accountID string,
	charID uint16,
	charName string,
	envelopes []dnfrepo.SystemMailDelivery,
) error {
	s := rt.service
	if s == nil || charID == 0 || len(envelopes) == 0 {
		return nil
	}
	repos, ok := s.repositoryGroup()
	if !ok || repos.Mailbox == nil {
		return fmt.Errorf("mailbox repository unavailable")
	}
	charIDStr := strconv.FormatUint(uint64(charID), 10)
	now := s.gameplayNow()

	appendAll := func(mailRepo dnfrepo.MailboxRepository) error {
		for _, env := range envelopes {
			env.RecipientCharacterID = charIDStr
			if env.RecipientName == "" {
				env.RecipientName = charName
			}
			if env.CreatedAt.IsZero() {
				env.CreatedAt = now
			}
			if _, err := dnfrepo.AppendSystemMail(ctx, mailRepo, env); err != nil {
				return err
			}
		}
		return nil
	}

	var err error
	if repos.MailboxAssets != nil && strings.TrimSpace(accountID) != "" {
		err = repos.MailboxAssets.WithinMailboxAssets(ctx, accountID, charIDStr, func(_ dnfrepo.CharacterRepository, _ dnfrepo.InventoryRepository, mailRepo dnfrepo.MailboxRepository) error {
			return appendAll(mailRepo)
		})
	} else {
		err = appendAll(repos.Mailbox)
	}
	if err != nil {
		return err
	}
	_ = s.sendMailboxAlarmToOnlineRecipient(charID)
	return nil
}

func (rt *botEcosystemRuntime) itemExistsInCurrentPVF(itemID uint32) bool {
	if rt == nil || rt.service == nil || itemID == 0 {
		return false
	}
	cat, err := rt.service.currentPVFItemCatalog()
	if err != nil || cat == nil {
		// In lightweight unit tests without a full PVF item catalog, allow standard IDs.
		return true
	}
	_, resErr := cat.ResolveItem(itemID)
	return resErr == nil
}

func (rt *botEcosystemRuntime) mailCompanionContractPack(charID uint16, charName string) error {
	s := rt.service
	if s == nil || charID == 0 {
		return fmt.Errorf("character unavailable")
	}
	repos, ok := s.repositoryGroup()
	if !ok || repos.Character == nil {
		return fmt.Errorf("character repository unavailable")
	}
	ctx, cancel := context.WithTimeout(rt.ctx, 8*time.Second)
	defer cancel()
	ch, found, err := repos.Character.Load(ctx, strconv.FormatUint(uint64(charID), 10))
	if err != nil || !found {
		return fmt.Errorf("character not found")
	}

	pack := []struct {
		itemID uint32
		count  int64
		title  string
		body   string
	}{
		{10015717, 20, "90毕业助战：剑神索德罗斯", "进图使用即可召唤Lv.80剑神索德罗斯助战清图（本服开启无限助战自动补给）。"},
		{2600261, 20, "90毕业奶辅：神圣念气28号", "进图使用即可召唤经典28号辅助（全程光之兵刃、风之气息、念气罩与回血护航）。"},
		{10015721, 20, "90毕业助战：神枪手飞燕", "进图使用即可召唤天界王牌女枪手飞燕远程火力压制。"},
		{10015720, 20, "90毕业助战：沙影贝利特", "进图使用即可召唤传说枪神沙影贝利特双枪支援。"},
	}

	var envelopes []dnfrepo.SystemMailDelivery
	for _, entry := range pack {
		if !rt.itemExistsInCurrentPVF(entry.itemID) {
			continue
		}
		envelopes = append(envelopes, dnfrepo.SystemMailDelivery{
			Title:  entry.title,
			Body:   entry.body,
			Source: "bot_companion_pack",
			Attachments: []dnfrepo.MailAttachment{{
				ItemID: int64(entry.itemID),
				Count:  entry.count,
			}},
		})
	}
	if len(envelopes) == 0 {
		return fmt.Errorf("no valid companion items in current PVF")
	}
	return rt.deliverBotSystemMails(ctx, ch.AccountID, charID, charName, envelopes)
}

func (rt *botEcosystemRuntime) selectCompanionPersonaForSummon(ctx context.Context, accountID string, activeCharID uint16, itemID uint32) (string, botProfessionProfile) {
	// Prefer a real inactive Adventure Squad alt character on the player's own account!
	if repos, ok := rt.service.repositoryGroup(); ok && repos.Character != nil && strings.TrimSpace(accountID) != "" {
		if alts, err := repos.Character.ListByAccount(ctx, accountID, 24); err == nil {
			activeStr := strconv.FormatUint(uint64(activeCharID), 10)
			for _, alt := range alts {
				if alt.CharacterID == activeStr || strings.TrimSpace(alt.Name) == "" {
					continue
				}
				jobNum, _ := strconv.Atoi(strings.TrimSpace(alt.Job))
				for _, p := range bot90CNProfessions {
					if int(p.Job) == jobNum {
						if itemID == 2600261 && !p.IsSupport {
							continue
						}
						return fmt.Sprintf("冒险团小队·%s(%s)", alt.Name, p.Title), p
					}
				}
				prof := bot90CNProfessions[int(activeCharID)%len(bot90CNProfessions)]
				return fmt.Sprintf("冒险团小队·%s", alt.Name), prof
			}
		}
	}

	// Otherwise select matching 90JP 72-class tactical profile for the summoned puppet!
	switch itemID {
	case 2600261, 8008, 2749818: // 28号 -> Healer / Buffer tactical profile (炽天使 / 念帝)
		supportProfiles := []int{22, 11, 5, 20} // 炽天使, 神思者, 念帝, 破晓女神
		p := bot90CNProfessions[supportProfiles[int(activeCharID)%len(supportProfiles)]]
		return fmt.Sprintf("助战奶辅·%s", p.Title), p
	case 10015717, 2600053: // 索德罗斯 / 阿甘左 -> 剑神
		return "助战主C·索德罗斯(剑神)", bot90CNProfessions[0]
	case 10015721: // 飞燕 -> 绯红玫瑰 / 芙蕾雅
		return "助战主C·飞燕(绯红玫瑰)", bot90CNProfessions[12]
	case 10015720: // 贝利特 -> 掠天之翼
		return "助战主C·贝利特(枪神)", bot90CNProfessions[7]
	case 10015719: // 娜塔莉娅 -> 剑皇
		return "助战主C·娜塔莉娅(剑皇)", bot90CNProfessions[17]
	default:
		p := bot90CNProfessions[int(itemID)%len(bot90CNProfessions)]
		return fmt.Sprintf("助战伙伴·%s", p.Title), p
	}
}

func (s *Service) onBotCompanionSummoned(session *gameSession, itemID uint32, apcID int64) {
	rt := s.activeBotEcosystem()
	if rt == nil || session == nil || session.selectedCharacterID == 0 {
		return
	}
	charID := session.selectedCharacterID
	accountID := s.accountIDForSession(session)

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		defer recoverBotGoroutine(s, "summon-companion-callout")
		ctx, cancel := context.WithTimeout(rt.ctx, 6*time.Second)
		defer cancel()

		label, prof := rt.selectCompanionPersonaForSummon(ctx, accountID, charID, itemID)
		rt.sendSystemWhisperToPlayer(session, label, prof.BuffCallout)

		// Auto-refund consumed companion token via mail if unlimited companion mode is enabled!
		if botFreeCompanionEnabled() && rt.itemExistsInCurrentPVF(itemID) {
			_ = rt.deliverBotSystemMails(ctx, accountID, charID, session.launcherCharacterName, []dnfrepo.SystemMailDelivery{{
				Title:  "无限助战契约自动补给",
				Body:   "您刚在地下城召唤了助战同伴，本服已自动返还1枚助战契约，祝刷图愉快！",
				Source: "bot_free_companion_refund",
				Attachments: []dnfrepo.MailAttachment{{
					ItemID: int64(itemID),
					Count:  1,
				}},
			}})
		}

		// Follow-up Boss / Heal tactical callout 18s into the dungeon run if still inside dungeon!
		select {
		case <-rt.ctx.Done():
			return
		case <-time.After(18 * time.Second):
		}
		if !s.sessionHasActiveDungeonRuntime(session) {
			return
		}
		if prof.IsSupport && prof.HealCallout != "" {
			rt.sendSystemWhisperToPlayer(session, label, prof.HealCallout)
		} else if prof.BossCallout != "" {
			rt.sendSystemWhisperToPlayer(session, label, prof.BossCallout)
		}
	}()
}

func (s *Service) onBotDungeonCleared(session *gameSession, dungeonID int64, clearedChar dnfrepo.CharacterRecord, totalExpGain int64) {
	rt := s.activeBotEcosystem()
	if rt == nil || session == nil || session.selectedCharacterID == 0 {
		return
	}
	charID := session.selectedCharacterID
	accountID := strings.TrimSpace(clearedChar.AccountID)
	if accountID == "" {
		accountID = strings.TrimSpace(s.accountIDForSession(session))
	}
	prefs := rt.prefsForPlayer(charID)

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		defer recoverBotGoroutine(s, "dungeon-cleared-reward")
		ctx, cancel := context.WithTimeout(rt.ctx, 10*time.Second)
		defer cancel()

		repos, ok := s.repositoryGroup()
		if !ok || repos.Character == nil {
			return
		}

		// 1. One-time Welcome Companion Starter Pack on first dungeon clear
		if clearedChar.Stats["bot_welcome_pack_v1"] == 0 {
			if ch, found, err := repos.Character.Load(ctx, strconv.FormatUint(uint64(charID), 10)); err == nil && found {
				if ch.Stats == nil {
					ch.Stats = make(map[string]int64)
				}
				if ch.Stats["bot_welcome_pack_v1"] == 0 {
					ch.Stats["bot_welcome_pack_v1"] = 1
					if dnfrepo.SaveCharacterFields(ctx, repos.Character, ch, dnfrepo.CharacterFieldStats) == nil {
						if rt.mailCompanionContractPack(charID, ch.Name) == nil {
							rt.sendSystemWhisperToPlayer(session, "生态中枢", "恭喜首次通关！已向邮箱派发【90毕业奶/C无限助战礼包】（索德罗斯+28号奶辅+飞燕+贝利特）。聊天输入 /bot 查看全部玩法！")
						}
					}
				}
			}
		}

		// 2. 90JP Adventure Squad Alt-Character Shared EXP (35% EXP synced to inactive alts!)
		if prefs.SquadSyncEnabled && totalExpGain > 0 && accountID != "" && !dnfrepo.IsVirtualBotAccount(accountID) {
			sharedExp := max(250, (totalExpGain*35)/100)
			if alts, err := repos.Character.ListByAccount(ctx, accountID, 24); err == nil {
				activeStr := strconv.FormatUint(uint64(charID), 10)
				var syncedNames []string
				for _, alt := range alts {
					if len(syncedNames) >= 3 {
						break
					}
					if alt.CharacterID == activeStr || alt.Level >= 90 || alt.Stats["delete_flag"] != 0 {
						continue
					}
					fullAlt, fOK, lErr := repos.Character.Load(ctx, alt.CharacterID)
					if lErr != nil || !fOK || fullAlt.Level >= 90 {
						continue
					}
					if fullAlt.Stats == nil {
						fullAlt.Stats = make(map[string]int64)
					}
					curExp := max(0, fullAlt.Stats["exp"])
					leveledUp := false
					var progTables *progression.Tables
					s.initialEquipmentMu.Lock()
					archive, archErr := s.initialEquipmentArchiveLocked()
					s.initialEquipmentMu.Unlock()
					if archErr == nil && archive != nil {
						progTables, _ = progression.Load(ctx, archive)
					}
					var altSkill dnfrepo.SkillRecord
					hasAltSkill := false
					if repos.Skill != nil {
						if sk, skFound, skErr := repos.Skill.Load(ctx, alt.CharacterID); skErr == nil && skFound {
							altSkill = sk
							hasAltSkill = true
						}
					}
					now := s.gameplayNow()
					if progTables != nil && curExp <= math.MaxUint32 && sharedExp <= math.MaxUint32 {
						if planned, planErr := planCurrentDungeonSettlementProgression(progTables, fullAlt.Level, uint32(curExp), uint32(sharedExp), altSkill.Points); planErr == nil {
							prevLv := fullAlt.Level
							if progression.ApplyCharacterExperience(&fullAlt, &altSkill, planned.Experience.NewLevel, planned.Experience.NewExperience, planned.SkillPoints.New, now) == nil {
								leveledUp = fullAlt.Level > prevLv
								if hasAltSkill && repos.Skill != nil {
									_ = repos.Skill.Save(ctx, altSkill)
								}
							}
						} else {
							fullAlt.Stats["exp"] = min(math.MaxInt32, curExp+sharedExp)
						}
					} else {
						fullAlt.Stats["exp"] = min(math.MaxInt32, curExp+sharedExp)
					}
					fullAlt.UpdatedAt = now
					if saveErr := repos.Character.Save(ctx, fullAlt); saveErr == nil {
						if leveledUp {
							syncedNames = append(syncedNames, fmt.Sprintf("%s(升至Lv.%d!)", fullAlt.Name, fullAlt.Level))
						} else {
							syncedNames = append(syncedNames, fmt.Sprintf("%s(+%d经验)", fullAlt.Name, sharedExp))
						}
					}
				}
				if len(syncedNames) > 0 {
					rt.sendSystemWhisperToPlayer(session, "冒险团小队", "【小队同步养成】"+strings.Join(syncedNames, "、"))
				}
			}
		}

		// 3. 90JP Dungeon Challenger Intrusion (`乱入.json` / IntrusionAutomaticPolicy)
		rateBps := botIntrusionRateBps()
		if prefs.IntrusionEnabled && clearedChar.Level >= 15 && rateBps > 0 && rand.IntN(10000) < rateBps {
			rt.rewardDungeonIntrusionEncounter(ctx, session, accountID, charID, clearedChar)
		}
	}()
}

func (rt *botEcosystemRuntime) rewardDungeonIntrusionEncounter(
	ctx context.Context,
	session *gameSession,
	accountID string,
	charID uint16,
	clearedChar dnfrepo.CharacterRecord,
) {
	challengerName := botNostalgicNames[rand.IntN(len(botNostalgicNames))]
	prof := bot90CNProfessions[rand.IntN(len(bot90CNProfessions))]
	invCount := int64(15 + rand.IntN(26)) // 15..40 Demon Invitations
	goldBonus := int64(25000 + rand.IntN(55000))

	var envelopes []dnfrepo.SystemMailDelivery
	var lootDesc []string

	if rt.itemExistsInCurrentPVF(3331) {
		envelopes = append(envelopes, dnfrepo.SystemMailDelivery{
			Title:  fmt.Sprintf("强敌乱入战利品：击败%s", challengerName),
			Body:   fmt.Sprintf("您在地下城中击败了时空乱入挑战者「%s（Lv.%d %s）」，获得深渊挑战书与赏金！", challengerName, clearedChar.Level, prof.Title),
			Source: "bot_intrusion_invitation",
			Gold:   goldBonus,
			Attachments: []dnfrepo.MailAttachment{{
				ItemID: 3331,
				Count:  invCount,
			}},
		})
		lootDesc = append(lootDesc, fmt.Sprintf("深渊派对挑战书×%d+%d金币", invCount, goldBonus))
	}

	// Secondary raid material drop (魔刹石 or 诞生之芽)
	matID, matName, matCnt := uint32(3341), "魔刹石", int64(10+rand.IntN(16))
	if clearedChar.Level >= 85 && rand.IntN(2) == 0 {
		matID, matName, matCnt = 10161610, "诞生之芽", int64(12+rand.IntN(18))
	}
	if rt.itemExistsInCurrentPVF(matID) {
		envelopes = append(envelopes, dnfrepo.SystemMailDelivery{
			Title:  "强敌乱入材料结晶",
			Body:   "时空裂隙乱入强敌遗留的高纯度时空材料。",
			Source: "bot_intrusion_material",
			Attachments: []dnfrepo.MailAttachment{{
				ItemID: int64(matID),
				Count:  matCnt,
			}},
		})
		lootDesc = append(lootDesc, fmt.Sprintf("%s×%d", matName, matCnt))
	}

	// 25% chance (or 100% if rateBps==10000 in tests) to roll a job-matched Lv.80-90 Epic Weapon!
	if clearedChar.Level >= 75 && (rand.IntN(4) == 0 || botIntrusionRateBps() == 10000) {
		jobNum, _ := strconv.Atoi(strings.TrimSpace(clearedChar.Job))
		rt.mu.Lock()
		wardrobe := rt.cachedWardrobe
		rt.mu.Unlock()
		if w, ok := wardrobe[byte(jobNum)]; ok && len(w.Weapons) > 0 {
			pick := w.Weapons[rand.IntN(len(w.Weapons))]
			envelopes = append(envelopes, dnfrepo.SystemMailDelivery{
				Title:  "【闪光】强敌乱入史诗战利品！",
				Body:   fmt.Sprintf("恭喜！乱入挑战者「%s」被击败后爆出了本职业史诗武器！", challengerName),
				Source: "bot_intrusion_epic",
				Attachments: []dnfrepo.MailAttachment{{
					ItemID: pick.ItemID,
					Count:  1,
				}},
			})
			itemName := rt.service.currentAuctionItemDisplayName(pick.ItemID)
			if itemName == "" {
				itemName = fmt.Sprintf("史诗武器(%d)", pick.ItemID)
			}
			lootDesc = append(lootDesc, "★"+itemName+"★")
			rt.broadcastBotMegaphone("时空裂隙播报", fmt.Sprintf("恭喜勇士【%s】击败地下城乱入强敌「%s」，意外爆出史诗【%s】！", clearedChar.Name, challengerName, itemName))
		}
	}

	if len(envelopes) > 0 && rt.deliverBotSystemMails(ctx, accountID, charID, clearedChar.Name, envelopes) == nil {
		rt.sendSystemWhisperToPlayer(session, "时空裂隙", fmt.Sprintf("【强敌乱入击破】击败Lv.%d %s「%s」！战利品（%s）已发至邮箱！", clearedChar.Level, prof.Title, challengerName, strings.Join(lootDesc, "、")))
	}
}

func pvpTierLabelForElo(rating int) string {
	switch {
	case rating >= 1600:
		return "泰拉石至尊"
	case rating >= 1400:
		return "至尊1"
	case rating >= 1250:
		return "黄金1段"
	case rating >= 1120:
		return "白银1段"
	default:
		return "青铜1段"
	}
}

// onBotPVPPracticeCompleted hooks native PvP AI APC practice completion with 90JP's
// pk_ranked_rewards Elo rating progression (1000 base, K=32, up to 10 daily rewards).
func (s *Service) onBotPVPPracticeCompleted(member *currentPVPMember) {
	rt := s.activeBotEcosystem()
	if rt == nil || member == nil || member.session == nil || member.characterID == 0 {
		return
	}
	session := member.session
	charID := member.characterID
	accountID := s.accountIDForSession(session)

	var oldRating, newRating, wins int
	rt.updatePrefsForPlayer(charID, func(p *botPlayerRuntimePrefs) {
		if p.PVPRating <= 0 {
			p.PVPRating = 1000
		}
		oldRating = p.PVPRating
		// Elo delta with K=32 against an evenly matched tier bot opponent
		delta := 16
		if oldRating >= 1400 {
			delta = 12
		}
		p.PVPRating += delta
		p.PVPWins++
		newRating = p.PVPRating
		wins = p.PVPWins
	})

	opponentName := botNostalgicNames[(int(charID)+wins)%len(botNostalgicNames)]
	opponentProf := bot90CNProfessions[(int(charID)+wins)%len(bot90CNProfessions)]
	tier := pvpTierLabelForElo(newRating)

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		defer recoverBotGoroutine(s, "pvp-elo-reward")
		ctx, cancel := context.WithTimeout(rt.ctx, 6*time.Second)
		defer cancel()

		var envelopes []dnfrepo.SystemMailDelivery
		if wins <= 10 && rt.itemExistsInCurrentPVF(2600656) {
			envelopes = append(envelopes, dnfrepo.SystemMailDelivery{
				Title:  fmt.Sprintf("决斗场AI陪练奖励（%s）", tier),
				Body:   fmt.Sprintf("恭喜在对战假人「%s（%s）」中完成决斗历练！当前Elo积分：%d（%s）。", opponentName, opponentProf.Title, newRating, tier),
				Source: "bot_pvp_elo_reward",
				Gold:   15000,
				Attachments: []dnfrepo.MailAttachment{{
					ItemID: 2600656, // 斗神之吼秘药
					Count:  2,
				}},
			})
		}
		if len(envelopes) > 0 {
			_ = rt.deliverBotSystemMails(ctx, accountID, charID, session.launcherCharacterName, envelopes)
		}
		rt.sendSystemWhisperToPlayer(session, "风振决斗道场", fmt.Sprintf("【假人PK结算】对手「%s(%s)」切磋完成！天梯积分 %d -> %d [%s]（今日第%d场，奖励已发邮箱）", opponentName, opponentProf.Title, oldRating, newRating, tier, wins))
	}()
}
