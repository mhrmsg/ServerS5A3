package dnfbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"longheng.io/server/internal/modules/dnf/profession"
	dnfquest "longheng.io/server/internal/modules/dnf/quest"
	dnfrepo "longheng.io/server/internal/modules/dnf/repository"
)

// bot_ecosystem_social.go implements:
//   - 70S2A3 5-category town & world megaphone chatter (recruitment, live-quoted
//     street trade, megaphone banter, world trade, fun dialogue);
//   - 70S2A3 s2a3_gm_web.dll BotSocialWorker + BotSocialMemory (persistent per-pair
//     conversation memory + optional OpenAI/DeepSeek-compatible LLM endpoint +
//     rich 90CN persona fallback + human-megaphone topic replies);
//   - Interactive in-game slash commands (/助战, /小队, /乱入, /市场, /bot).

func encodeBotChatGB18030(text string, maxBytes int) []byte {
	text = strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(text), "\r", " "), "\n", " ")
	if text == "" {
		return nil
	}
	if maxBytes <= 0 {
		maxBytes = 210
	}
	runes := []rune(text)
	for len(runes) > 0 {
		candidate := string(runes)
		if encoded, ok := encodeBroadcastNoticeGB18030(candidate, maxBytes); ok {
			return encoded
		}
		encoded, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(candidate))
		if err == nil && len(encoded) > 0 && len(encoded) <= maxBytes && bytes.IndexByte(encoded, 0) < 0 {
			return encoded
		}
		runes = runes[:len(runes)-1]
	}
	return nil
}

func decodeBotChatGB18030(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	if err == nil && utf8.Valid(decoded) {
		return strings.TrimSpace(string(decoded))
	}
	if utf8.Valid(raw) {
		return strings.TrimSpace(string(raw))
	}
	return ""
}

func (rt *botEcosystemRuntime) humanOnlineSessions() []boundGameSessionCharacter {
	if rt == nil || rt.service == nil {
		return nil
	}
	var out []boundGameSessionCharacter
	for _, snap := range rt.service.onlineGameSessionCharacterSnapshots() {
		if snap.session == nil || snap.session.isVirtualBot || snap.session.conn == nil || snap.session.loginRevoked.Load() {
			continue
		}
		out = append(out, snap)
	}
	return out
}

func (rt *botEcosystemRuntime) broadcastBotMegaphone(senderName, text string) {
	if rt == nil || rt.service == nil {
		return
	}
	humans := rt.humanOnlineSessions()
	if len(humans) == 0 {
		return
	}
	senderBytes := encodeBotChatGB18030(senderName, maxBroadcastNoticeSenderBytes)
	msgBytes := encodeBotChatGB18030(text, maxBroadcastNoticeMessageBytes)
	if len(senderBytes) == 0 || len(msgBytes) == 0 {
		return
	}
	for _, target := range humans {
		_ = rt.service.queueBroadcastNoticeDelivery(target, "megaphone", senderName, senderBytes, msgBytes, nil)
	}
}

func (rt *botEcosystemRuntime) broadcastBotAreaChat(bot *botManagedActor, text string) {
	s := rt.service
	if s == nil || s.onlinePlayers == nil || bot == nil || bot.Session == nil {
		return
	}
	msgBytes := encodeBotChatGB18030(text, 200)
	if len(msgBytes) == 0 {
		return
	}
	s.pinTownSpeaker(bot.Session)
	body := buildCurrentAreaChatNoticeBody(0, bot.CharID, msgBytes)
	peers := s.onlinePlayers.GetAreaScopePlayers(bot.TownID, bot.AreaID, bot.ChannelID, 0, "")
	for _, peer := range peers {
		if peer.CharacterID == bot.CharID || peer.Session == nil || peer.Session.isVirtualBot || peer.Session.conn == nil {
			continue
		}
		recipient := peer.Session
		peerSnap := peer
		if recipient.events != nil && recipient.events.loop != nil {
			s.queueTownPeerDeliveryPolicy(peerSnap, "bot_area_chat", nil, func() error {
				if err := s.ensureTownNoticeActor(peerSnap, bot.Session, bot.CharID); err != nil {
					return nil
				}
				_ = s.sendGameUpperRawClassCodec(recipient, currentAreaChatNotifyOpcode, body, 0, true)
				return nil
			}, true, nil)
		} else {
			_ = s.ensureTownNoticeActor(peerSnap, bot.Session, bot.CharID)
			_ = s.sendGameUpperRawClassCodec(recipient, currentAreaChatNotifyOpcode, body, 0, true)
		}
	}
}

func (rt *botEcosystemRuntime) sendSystemWhisperToPlayer(session *gameSession, senderLabel string, text string) {
	s := rt.service
	if s == nil || session == nil || session.conn == nil {
		return
	}
	msgBytes := encodeBotChatGB18030(text, 235)
	if len(msgBytes) == 0 {
		return
	}
	var w packetWriter
	w.writeBytes([]byte{1, 0})
	w.writeRawDstr(rosterNameBytes(senderLabel))
	w.writeByte(0)
	w.writeRawDstr(msgBytes)
	w.writeRawDstr(nil)
	pkt := w.bytes()
	identity, ok := s.boundGameSessionCharacterSnapshot(session)
	if ok && session.events != nil && session.events.loop != nil {
		_ = s.tryPostGameSessionCharacterEvent(session, "bot-system-whisper", identity.character, identity.generation, func() error {
			if !s.boundGameSessionCharacterCurrent(identity) {
				return nil
			}
			return s.sendGameUpperRawClassCodec(session, currentOfficialWhisperNotifyOpcode, pkt, 0, true)
		})
		return
	}
	_ = s.sendGameUpperRawClassCodec(session, currentOfficialWhisperNotifyOpcode, pkt, 0, true)
}

func (rt *botEcosystemRuntime) pickBotNearHuman() *botManagedActor {
	s := rt.service
	if s == nil || s.onlinePlayers == nil {
		return nil
	}
	humans := rt.humanOnlineSessions()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, h := range humans {
		info, ok := s.onlinePlayers.PlayerForCharacter(h.character)
		if !ok {
			continue
		}
		var sameArea []*botManagedActor
		for _, b := range rt.townBots {
			if b.ChannelID == info.ChannelID && b.TownID == info.TownID && b.AreaID == info.AreaID {
				sameArea = append(sameArea, b)
			}
		}
		if len(sameArea) > 0 {
			return sameArea[rand.IntN(len(sameArea))]
		}
	}
	for _, b := range rt.townBots {
		return b
	}
	return nil
}

func (rt *botEcosystemRuntime) broadcastRandomAreaCrowdReaction() {
	bot := rt.pickBotNearHuman()
	if bot == nil {
		return
	}
	line := botScammerCrowdReactions[rand.IntN(len(botScammerCrowdReactions))]
	rt.broadcastBotAreaChat(bot, line)
}

func (rt *botEcosystemRuntime) tickAmbientChatter() {
	if len(rt.humanOnlineSessions()) == 0 {
		return
	}
	bot := rt.pickBotNearHuman()
	if bot == nil {
		return
	}
	kind := rand.IntN(5)
	switch kind {
	case 0: // 1. Dungeon-gate & raid recruitment (town area bubble)
		line := botChatterRecruitment[rand.IntN(len(botChatterRecruitment))]
		rt.broadcastBotAreaChat(bot, line)
	case 1: // 2. Street live-quoted trading (town area bubble)
		spec := bot90CNMarketCatalog[rand.IntN(len(bot90CNMarketCatalog))]
		quote := rt.currentMarketQuote(spec.ItemID)
		line := fmt.Sprintf("长期收【%s】%d金/个，直接挂拍卖行秒收秒结！", spec.Name, quote)
		if rand.IntN(2) == 0 {
			line = fmt.Sprintf("拍卖行刚补了一批【%s】约%d金/个，需要的兄弟自取~", spec.Name, quote)
		}
		rt.broadcastBotAreaChat(bot, line)
	case 2: // 3. World megaphone nostalgia banter
		line := botChatterBanter[rand.IntN(len(botChatterBanter))]
		rt.broadcastBotMegaphone(bot.Name, line)
	case 3: // 4. World megaphone bulk trade
		spec := bot90CNMarketCatalog[rand.IntN(len(bot90CNMarketCatalog))]
		quote := rt.currentMarketQuote(spec.ItemID)
		line := fmt.Sprintf("无限收%s（%d金以内挂拍卖行直接秒拍），大量出各类团本深渊材料！", spec.Name, (quote*115)/100)
		rt.broadcastBotMegaphone(bot.Name, line)
	default: // 5. Fun dialogue
		line := botChatterFun[rand.IntN(len(botChatterFun))]
		rt.broadcastBotAreaChat(bot, line)
	}
}

func (rt *botEcosystemRuntime) botActorByCharID(charID uint16) *botManagedActor {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if b := rt.townBots[charID]; b != nil {
		return b
	}
	if b := rt.disjointBots[charID]; b != nil {
		return b
	}
	if b := rt.offlineClones[charID]; b != nil {
		return b
	}
	for _, b := range rt.marketBots {
		if b.CharID == charID {
			return b
		}
	}
	return nil
}

// generateBotSocialReply implements 70S2A3's BotSocialWorker + BotSocialMemory:
//   - calls OpenAI/DeepSeek-compatible `/chat/completions` when DNFBRIDGE_BOT_SOCIAL_API_KEY
//     is configured, returning JSON {"text":"...","memory":"..."} to evolve long-term memory;
//   - seamlessly falls back to an intelligent 90CN persona engine with dialogue memory.
func (rt *botEcosystemRuntime) generateBotSocialReply(playerID uint16, playerName string, bot *botManagedActor, userText string, isMegaphone bool) string {
	userText = strings.TrimSpace(userText)
	if bot == nil {
		return "在呢兄弟，刚清完一波深渊！"
	}
	prof := bot90CNProfessions[bot.ProfileIndex%len(bot90CNProfessions)]
	memKey := fmt.Sprintf("%d->%d", playerID, bot.CharID)

	rt.mu.Lock()
	entry := rt.socialMemory[memKey]
	if entry == nil {
		entry = &botSocialMemoryEntry{}
		rt.socialMemory[memKey] = entry
	}
	summary := entry.Summary
	recentCopy := append([]string(nil), entry.Recent...)
	rt.mu.Unlock()

	if llmText, llmMem, ok := rt.tryCallBotSocialLLM(playerName, bot, prof, summary, recentCopy, userText, isMegaphone); ok && llmText != "" {
		rt.recordBotSocialTurn(memKey, playerName, userText, llmText, llmMem)
		return llmText
	}

	reply := rt.contextualPersonaFallback(playerName, bot, prof, summary, len(recentCopy), userText, isMegaphone)
	newMem := summary
	if newMem == "" {
		newMem = fmt.Sprintf("认识了玩家%s，聊过:%s", playerName, truncateRunes(userText, 18))
	}
	rt.recordBotSocialTurn(memKey, playerName, userText, reply, newMem)
	return reply
}

func truncateRunes(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes])
}

func (rt *botEcosystemRuntime) recordBotSocialTurn(memKey, playerName, userText, botReply, updatedSummary string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	entry := rt.socialMemory[memKey]
	if entry == nil {
		entry = &botSocialMemoryEntry{}
		rt.socialMemory[memKey] = entry
	}
	entry.Recent = append(entry.Recent, fmt.Sprintf("%s:%s | 我:%s", playerName, truncateRunes(userText, 28), truncateRunes(botReply, 32)))
	if len(entry.Recent) > 6 {
		entry.Recent = entry.Recent[len(entry.Recent)-6:]
	}
	if strings.TrimSpace(updatedSummary) != "" {
		entry.Summary = truncateRunes(strings.TrimSpace(updatedSummary), 96)
	}
	entry.UpdatedAt = time.Now()
}

func (rt *botEcosystemRuntime) tryCallBotSocialLLM(
	playerName string,
	bot *botManagedActor,
	prof botProfessionProfile,
	summary string,
	recent []string,
	userText string,
	isMegaphone bool,
) (string, string, bool) {
	apiKey := strings.TrimSpace(os.Getenv(botSocialAPIKeyEnv))
	if apiKey == "" {
		return "", "", false
	}
	apiURL := strings.TrimSpace(os.Getenv(botSocialAPIURLEnv))
	if apiURL == "" {
		apiURL = "https://api.deepseek.com/v1/chat/completions"
	}
	model := strings.TrimSpace(os.Getenv(botSocialModelEnv))
	if model == "" {
		model = "deepseek-chat"
	}

	sceneHint := "当前是本玩家与你的私聊/附近对话，按真实记忆自然接话。"
	if isMegaphone {
		sceneHint = "只有你被选中接玩家世界喇叭，先回应话题，不发无关叫卖。"
	}
	sysPrompt := fmt.Sprintf(
		"你是DNF 90怀旧服（安徒恩/卢克/魔界深渊时代）里的角色「%s」（Lv.%d %s）。%s "+
			"语气像老玩家，单句控制在45字内，不带换行。被问是否真人应大方承认是服务器AI冒险伙伴。"+
			"长期记忆：%s。近期对话：%s。"+
			"整个响应只能是一个JSON对象：{\"text\":\"回复短句\",\"memory\":\"更新后的简短记忆摘要\"}。",
		bot.Name, bot.Level, prof.Title, sceneHint, summary, strings.Join(recent, " ; "),
	)

	reqBody, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": sysPrompt},
			{"role": "user", "content": fmt.Sprintf("玩家「%s」对你说：%s", playerName, userText)},
		},
		"temperature": 0.8,
		"max_tokens":  140,
	})

	ctx, cancel := context.WithTimeout(rt.ctx, 5*time.Second)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(reqBody))
	if err != nil {
		return "", "", false
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		return "", "", false
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &parsed) != nil || len(parsed.Choices) == 0 {
		return "", "", false
	}
	content := strings.TrimSpace(parsed.Choices[0].Message.Content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	content = strings.TrimSpace(content)

	var out struct {
		Text   string `json:"text"`
		Memory string `json:"memory"`
	}
	if json.Unmarshal([]byte(content), &out) == nil && strings.TrimSpace(out.Text) != "" {
		return truncateRunes(strings.TrimSpace(out.Text), 68), strings.TrimSpace(out.Memory), true
	}
	return truncateRunes(content, 68), "", content != ""
}

func (rt *botEcosystemRuntime) contextualPersonaFallback(
	playerName string,
	bot *botManagedActor,
	prof botProfessionProfile,
	summary string,
	turnCount int,
	userText string,
	isMegaphone bool,
) string {
	low := strings.ToLower(userText)
	switch {
	case strings.Contains(low, "真人") || strings.Contains(low, "假人") || strings.Contains(low, "人机") || strings.Contains(low, "ai"):
		return fmt.Sprintf("哈哈被你看出来啦，我是驻扎本服的90级%s助战伙伴%s，需要帮手在聊天框打 /助战 就能领契约带我刷图！", prof.Title, bot.Name)
	case strings.Contains(low, "多少钱") || strings.Contains(low, "价格") || strings.Contains(low, "拍卖") || strings.Contains(low, "魔刹石") || strings.Contains(low, "挑战书") || strings.Contains(low, "矛盾"):
		mPrice := rt.currentMarketQuote(3341)
		cPrice := rt.currentMarketQuote(3331)
		return fmt.Sprintf("刚看了眼拍卖行，魔刹石大概%d金、挑战书%d金，你挂合理价商盟秒收发邮件！", mPrice, cPrice)
	case strings.Contains(low, "组") || strings.Contains(low, "带") || strings.Contains(low, "刷图") || strings.Contains(low, "深渊") || strings.Contains(low, "卢克") || strings.Contains(low, "安徒恩"):
		if prof.IsSupport {
			return fmt.Sprintf("随时待命！我是%s辅助（%s），聊天输入 /助战 领召集令就能进图全程加Buff回血！", prof.Title, truncateRunes(prof.BuffCallout, 18))
		}
		return fmt.Sprintf("走起啊%s！我%s输出拉满，你在聊天打 /助战 领索德罗斯或28号契约，过图一路秒！", playerName, prof.Title)
	case strings.Contains(low, "分解"):
		return "各大主城和副本门口都有「满级分解」伙伴摆着11级700耐久免费分解机，直接点机器就能分！"
	case strings.Contains(low, "强化") || strings.Contains(low, "凯丽") || strings.Contains(low, "碎") || strings.Contains(low, "增幅"):
		return "别提了，凯丽和克伦特今天吞了我好几千万金币，垫子连成三手主武器啪一下碎了！"
	case strings.Contains(low, "闪") || strings.Contains(low, "史诗") || strings.Contains(low, "荒古") || strings.Contains(low, "恍惚"):
		return fmt.Sprintf("借%s吉言！祝你下把时间广场直接双黄出清泉流响+荒古毕业武器！", playerName)
	case isMegaphone:
		return fmt.Sprintf("@%s 收到老哥喇叭！祝今天深渊把把闪光、团本翻金牌！", playerName)
	case turnCount > 0 && summary != "":
		return fmt.Sprintf("又聊上啦%s！我这%s刚整好装备，今天准备冲哪张图？随时喊我！", playerName, prof.Title)
	default:
		greetings := []string{
			fmt.Sprintf("你好呀%s！我是%d级%s，今天疲劳刷完了吗？聊天输入 /bot 可看全套助战与乱入指令哦~", playerName, bot.Level, prof.Title),
			fmt.Sprintf("在呢%s！刚在赫顿玛尔歇脚，祝你今天深渊把把闪金光！", playerName),
			fmt.Sprintf("哈哈%s好巧，我正准备去魔界刷两把裂缝，有好货记得挂拍卖行互通有无！", playerName),
		}
		return greetings[int(playerIDOrZero(playerName)+int(bot.CharID))%len(greetings)]
	}
}

func playerIDOrZero(s string) int {
	return len(s)
}

func (s *Service) handleWhisperToVirtualBot(
	ctx context.Context,
	sourceSession *gameSession,
	botSession *gameSession,
	opcode uint16,
	request currentPeerChatRequest,
	sourceID uint16,
	repositories dnfrepo.Group,
) error {
	source, sourceFound, sourceErr := repositories.Character.Load(ctx, strconv.Itoa(int(sourceID)))
	target, targetFound, targetErr := repositories.Character.Load(ctx, strconv.Itoa(int(request.TargetID)))
	if sourceErr != nil || targetErr != nil || !sourceFound || !targetFound {
		return s.sendGameUpperFailure(sourceSession, opcode, 1)
	}
	if err := s.sendGameUpperSuccess(sourceSession, opcode, nil); err != nil {
		return err
	}
	group := currentAdventureCharacterServerGroup(source)
	detached := isCurrentPrivateWhisperType(request.MessageType)
	if detached {
		echo := buildCurrentOfficialWhisperBody(group, source.Name, target.Name, request.Message)
		if err := s.sendGameUpperRawClassCodec(sourceSession, currentOfficialWhisperNotifyOpcode, echo, 0, true); err != nil {
			return err
		}
	}

	rt := s.activeBotEcosystem()
	if rt == nil {
		return nil
	}
	bot := rt.botActorByCharID(request.TargetID)
	if bot == nil {
		bot = &botManagedActor{CharID: request.TargetID, Name: target.Name, Level: byte(max(1, target.Level))}
	}
	userText := decodeBotChatGB18030(request.Message)
	if userText == "" {
		return nil
	}

	identity, bound := s.boundGameSessionCharacterSnapshot(sourceSession)
	if !bound {
		return nil
	}
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		defer recoverBotGoroutine(s, "whisper-reply")
		replyText := rt.generateBotSocialReply(sourceID, source.Name, bot, userText, false)
		replyBytes := encodeBotChatGB18030(replyText, 235)
		if len(replyBytes) == 0 {
			return
		}
		delay := time.Duration(900+rand.IntN(1100)) * time.Millisecond
		if testing.Testing() {
			delay = 25 * time.Millisecond
		}
		select {
		case <-rt.ctx.Done():
			return
		case <-time.After(delay):
		}
		var body []byte
		if detached {
			body = buildCurrentOfficialWhisperBody(0, target.Name, target.Name, replyBytes)
		} else {
			var w packetWriter
			w.writeBytes([]byte{1, 0})
			w.writeRawDstr(rosterNameBytes(target.Name))
			w.writeByte(0)
			w.writeRawDstr(replyBytes)
			w.writeRawDstr(nil)
			body = w.bytes()
		}
		if sourceSession.events != nil && sourceSession.events.loop != nil {
			_ = s.tryPostGameSessionCharacterEvent(sourceSession, "bot-whisper-reply", identity.character, identity.generation, func() error {
				if !s.boundGameSessionCharacterCurrent(identity) {
					return nil
				}
				return s.sendGameUpperRawClassCodec(sourceSession, currentOfficialWhisperNotifyOpcode, body, 0, true)
			})
		} else {
			_ = s.sendGameUpperRawClassCodec(sourceSession, currentOfficialWhisperNotifyOpcode, body, 0, true)
		}
	}()
	return nil
}

func (s *Service) onHumanAreaChatCommitted(session *gameSession, sourceID uint16, playerName string, rawMsg []byte) {
	rt := s.activeBotEcosystem()
	if rt == nil || session == nil || s.onlinePlayers == nil {
		return
	}
	text := decodeBotChatGB18030(rawMsg)
	if text == "" || strings.HasPrefix(text, "/") {
		return
	}
	info, ok := s.onlinePlayers.PlayerForCharacter(sourceID)
	if !ok {
		return
	}
	areaKey := [3]int{info.ChannelID, int(info.TownID), int(info.AreaID)}
	now := time.Now()
	rt.mu.Lock()
	if next, exists := rt.areaReplyNextAt[areaKey]; exists && now.Before(next) {
		rt.mu.Unlock()
		return
	}
	var candidates []*botManagedActor
	for _, b := range rt.townBots {
		if b.ChannelID == info.ChannelID && b.TownID == info.TownID && b.AreaID == info.AreaID {
			candidates = append(candidates, b)
		}
	}
	if len(candidates) == 0 {
		rt.mu.Unlock()
		return
	}
	rt.areaReplyNextAt[areaKey] = now.Add(8 * time.Second)
	speaker := candidates[rand.IntN(len(candidates))]
	rt.mu.Unlock()

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		defer recoverBotGoroutine(s, "area-chat-reply")
		reply := rt.generateBotSocialReply(sourceID, playerName, speaker, text, false)
		delay := time.Duration(1200+rand.IntN(1200)) * time.Millisecond
		if testing.Testing() {
			delay = 25 * time.Millisecond
		}
		select {
		case <-rt.ctx.Done():
			return
		case <-time.After(delay):
			rt.broadcastBotAreaChat(speaker, reply)
		}
	}()
}

func (s *Service) onHumanMegaphoneCommitted(playerName string, rawMsg []byte) {
	rt := s.activeBotEcosystem()
	if rt == nil {
		return
	}
	text := decodeBotChatGB18030(rawMsg)
	if text == "" {
		return
	}
	speaker := rt.pickBotNearHuman()
	if speaker == nil {
		return
	}
	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		defer recoverBotGoroutine(s, "megaphone-reply")
		reply := rt.generateBotSocialReply(0, playerName, speaker, text, true)
		select {
		case <-rt.ctx.Done():
			return
		case <-time.After(2200 * time.Millisecond):
			rt.broadcastBotMegaphone(speaker.Name, reply)
		}
	}()
}

func (rt *botEcosystemRuntime) prefsForPlayer(charID uint16) botPlayerRuntimePrefs {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	p := rt.playerPrefs[charID]
	if p == nil {
		p = &botPlayerRuntimePrefs{
			IntrusionEnabled: true,
			SquadSyncEnabled: true,
			PVPRating:        1000,
		}
		rt.playerPrefs[charID] = p
	}
	return *p
}

func (rt *botEcosystemRuntime) updatePrefsForPlayer(charID uint16, mutate func(*botPlayerRuntimePrefs)) botPlayerRuntimePrefs {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	p := rt.playerPrefs[charID]
	if p == nil {
		p = &botPlayerRuntimePrefs{
			IntrusionEnabled: true,
			SquadSyncEnabled: true,
			PVPRating:        1000,
		}
		rt.playerPrefs[charID] = p
	}
	mutate(p)
	return *p
}

// tryHandleBotSlashCommand provides an instant in-game command console via normal chat:
//
//	/bot | /帮助         -> command overview & live bot/market summary
//	/助战                -> mails a free 90CN Companion Contract Pack (索德罗斯+28号奶辅+飞燕+贝利特)
//	/小队 [开|关]        -> toggles 90JP Adventure Squad alt-character shared EXP & town presence
//	/乱入 [开|关]        -> toggles 90JP Dungeon Challenger Intrusion & bonus Epic/Invitation drops
//	/市场 [甩卖]         -> shows live dynamic auction quotes (or triggers a flash-sale event)
func (s *Service) tryHandleBotSlashCommand(
	session *gameSession,
	opcode uint16,
	character dnfrepo.CharacterRecord,
	group byte,
	rawMessage []byte,
) (bool, error) {
	text := strings.TrimSpace(decodeBotChatGB18030(rawMessage))
	if !strings.HasPrefix(text, "/") {
		return false, nil
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false, nil
	}
	cmd := strings.ToLower(fields[0])
	switch cmd {
	case "/bot", "/ai", "/帮助", "/组队", "/拉人", "/假人组队", "/退队", "/解散", "/助战", "/小队", "/乱入", "/市场", "/主线", "/解锁":
	default:
		return false, nil
	}

	// Acknowledge chat command cleanly without leaking slash text into public town chat.
	if err := s.sendGameUpperSuccess(session, opcode, nil); err != nil {
		return true, err
	}
	rt := s.activeBotEcosystem()
	if rt == nil {
		return true, nil
	}
	charID := selectedCharacterID(session)
	arg := ""
	if len(fields) > 1 {
		arg = strings.ToLower(strings.TrimSpace(fields[1]))
	}

	switch cmd {
	case "/组队", "/拉人", "/假人组队":
		desired := 3
		if n, parseErr := strconv.Atoi(arg); parseErr == nil && n >= 1 && n <= 3 {
			desired = n
		}
		cnt, names, err := rt.quickAssembleBotPartyForSession(session, desired)
		if err != nil {
			rt.sendSystemWhisperToPlayer(session, "组队助手", fmt.Sprintf("召集假人入队提示：%v", err))
		} else {
			rt.sendSystemWhisperToPlayer(session, "组队助手", fmt.Sprintf("已召集 %d 名冒险家【%s】加入你的队伍！直接走传送门进图即可零卡顿自动随同作战（无需消耗人偶）~", cnt, strings.Join(names, "、")))
		}
	case "/退队", "/解散":
		removed := rt.dismissBotsFromPlayerParty(session)
		if removed > 0 {
			rt.sendSystemWhisperToPlayer(session, "组队助手", fmt.Sprintf("已请离 %d 名假人队友，恢复单人状态。", removed))
		} else {
			rt.sendSystemWhisperToPlayer(session, "组队助手", "当前队伍中没有假人队友。")
		}
	case "/助战":
		if err := rt.mailCompanionContractPack(charID, character.Name); err != nil {
			rt.sendSystemWhisperToPlayer(session, "助战指挥官", fmt.Sprintf("助战补给发送失败：%v", err))
		} else {
			rt.sendSystemWhisperToPlayer(session, "助战指挥官", "【90毕业助战补给】已发至邮箱！含索德罗斯(剑神C)、28号(念气罩光兵回血奶辅)、飞燕、贝利特各20个，进图使用不耗库存且享72职业战术台词支援！")
		}
	case "/小队":
		prefs := rt.updatePrefsForPlayer(charID, func(p *botPlayerRuntimePrefs) {
			switch arg {
			case "关", "off", "0":
				p.SquadSyncEnabled = false
			case "开", "on", "1":
				p.SquadSyncEnabled = true
			default:
				p.SquadSyncEnabled = !p.SquadSyncEnabled
			}
		})
		stateStr := "已开启（通关副本时同账号未满级冒险团小号自动分摊35%经验并驻留主城散步）"
		if !prefs.SquadSyncEnabled {
			stateStr = "已关闭"
		}
		rt.sendSystemWhisperToPlayer(session, "冒险团管家", "【90JP冒险团小队联动】"+stateStr)
	case "/乱入":
		prefs := rt.updatePrefsForPlayer(charID, func(p *botPlayerRuntimePrefs) {
			switch arg {
			case "关", "off", "0":
				p.IntrusionEnabled = false
			case "开", "on", "1":
				p.IntrusionEnabled = true
			default:
				p.IntrusionEnabled = !p.IntrusionEnabled
			}
		})
		stateStr := "已开启（通关普通地下城有概率遭遇深渊强敌乱入并额外邮件掉落挑战书/史诗装备）"
		if !prefs.IntrusionEnabled {
			stateStr = "已关闭"
		}
		rt.sendSystemWhisperToPlayer(session, "时空裂隙观察者", "【90JP地下城强敌乱入】"+stateStr)
	case "/市场":
		if arg == "甩卖" || arg == "活动" {
			n := rt.triggerQuittingFlashSaleEvent()
			rt.sendSystemWhisperToPlayer(session, "阿拉德商会", fmt.Sprintf("已触发退坑清仓1折甩卖活动（上架%d组骨折物资），快打开拍卖行抢购！", n))
		} else {
			rt.sendSystemWhisperToPlayer(session, "阿拉德商会", fmt.Sprintf(
				"实时动态行情：无色%d金 | 魔刹石%d金 | 诞生之芽%d金 | 数据芯片%d金 | 挑战书%d金 | 矛盾%d金（玩家合理挂单60秒内自动秒收）",
				rt.currentMarketQuote(3037), rt.currentMarketQuote(3341), rt.currentMarketQuote(10161610),
				rt.currentMarketQuote(10099829), rt.currentMarketQuote(3331), rt.currentMarketQuote(3242),
			))
		}
	case "/主线", "/解锁":
		cleared, cutoff, err := s.sweepMainStoryQuestsForSession(session, character)
		if err != nil {
			rt.sendSystemWhisperToPlayer(session, "使命向导", fmt.Sprintf("主线清理失败：%v", err))
		} else if cleared == 0 {
			rt.sendSystemWhisperToPlayer(session, "使命向导", fmt.Sprintf("当前Lv.%d及以下的前置主线与城镇区域门槛均已全部解锁完毕！", cutoff))
		} else {
			rt.sendSystemWhisperToPlayer(session, "使命向导", fmt.Sprintf("已一键完成Lv.%d及以下前置主线共%d条，对应等级城镇与新区域已全部解锁！", cutoff, cleared))
		}
	default: // /bot, /ai, /帮助
		rt.mu.Lock()
		tCnt, dCnt, oCnt := len(rt.townBots), len(rt.disjointBots), len(rt.offlineClones)
		rt.mu.Unlock()
		prefs := rt.prefsForPlayer(charID)
		rt.sendSystemWhisperToPlayer(session, "生态中枢", fmt.Sprintf(
			"在线假人%d名 | 11级免费分解机%d台 | 离线真身%d名 | 小队养成:%t | 强敌乱入:%t | PK积分:%d。指令：/组队 [1-3] /退队 /助战 /主线 /小队 /乱入 /市场 [甩卖]",
			tCnt, dCnt, oCnt, prefs.SquadSyncEnabled, prefs.IntrusionEnabled, prefs.PVPRating,
		))
	}
	return true, nil
}

func (s *Service) sweepMainStoryQuestsForSession(session *gameSession, character dnfrepo.CharacterRecord) (int, int, error) {
	if s == nil || session == nil || session.selectedCharacterID == 0 {
		return 0, 0, fmt.Errorf("未绑定在线角色")
	}
	if character.Level <= 1 {
		return 0, 0, fmt.Errorf("Lv.2以上角色才可使用主线一键解锁")
	}
	repos, ok := s.repositoryGroup()
	if !ok || repos.CharacterSettlement == nil || repos.Quest == nil {
		return 0, 0, fmt.Errorf("任务仓储未就绪")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	quests, err := s.loadQuestCatalog(ctx)
	if err != nil || quests == nil {
		return 0, 0, fmt.Errorf("任务目录加载失败")
	}
	job, err := strconv.Atoi(strings.TrimSpace(character.Job))
	if err != nil {
		return 0, 0, fmt.Errorf("职业编码无效")
	}
	grow, valid := dnfrepo.CharacterGrowTypeInDomain(character)
	if !valid {
		return 0, 0, fmt.Errorf("转职成长阶段无效")
	}
	now := s.gameplayNow()
	charIDStr := strconv.Itoa(int(session.selectedCharacterID))

	// Ensure already-advanced characters (e.g. migrated accounts) have their Lv.15
	// Origin 1st-job epic gate (6931..7002 / 7104) marked completed before sweeping.
	firstBranch, _ := profession.Decode(byte(grow))
	if firstBranch > 0 {
		if d3155, ok3155 := quests.Find(3155); ok3155 {
			dummy3153 := dnfrepo.QuestRecord{States: map[int64]dnfrepo.QuestState{3153: {Status: "completed"}}}
			baseElig := dnfquest.CharacterEligibility{Level: 15, Job: job, GrowType: 0}
			var matchedFQ *dnfquest.Definition
			for _, grp := range d3155.PreRequiredGroups {
				for _, pid := range grp {
					pd, exists := quests.Find(pid)
					if !exists {
						continue
					}
					req, pErr := profession.ParseReward(pd.JobChangeQuest, pd.RewardType, pd.RewardIntData)
					if pErr != nil || req.Kind != profession.KindClassChange || req.GrowNumber != firstBranch {
						continue
					}
					if _, accErr := quests.PlanAccept(baseElig, dummy3153, pd.ID); accErr != nil {
						continue
					}
					matchedFQ = &pd
					break
				}
				if matchedFQ != nil {
					break
				}
			}
			if matchedFQ != nil {
				_ = repos.CharacterSettlement.WithinCharacterSettlement(ctx, charIDStr, func(tx dnfrepo.Group) error {
					rec, found, lErr := tx.Quest.Load(ctx, charIDStr)
					if lErr != nil {
						return lErr
					}
					if !found {
						rec = dnfrepo.QuestRecord{CharacterID: charIDStr}
					}
					if rec.States == nil {
						rec.States = map[int64]dnfrepo.QuestState{}
					}
					if st, exists := rec.States[matchedFQ.ID]; exists && strings.EqualFold(st.Status, "completed") {
						return nil
					}
					rec.CharacterID = charIDStr
					rec.States[matchedFQ.ID] = dnfrepo.QuestState{
						Status:    "completed",
						UpdatedAt: now,
						Extra: map[string]string{
							"pvf_path":             matchedFQ.Path,
							"quest_type":           matchedFQ.Type,
							"reward_state":         "granted",
							"auto_completed":       "true",
							"auto_complete_reason": "already_achieved_first_job_gate",
						},
					}
					rec.UpdatedAt = now
					return dnfrepo.SaveQuestFields(ctx, tx.Quest, rec, dnfrepo.QuestFieldStates)
				})
			}
		}
	}

	cutoff := character.Level - 1
	if cutoff > 89 {
		cutoff = 89
	}
	owner, err := dnfquest.NewOwner(repos)
	if err != nil {
		return 0, cutoff, err
	}
	elig := dnfquest.CharacterEligibility{Level: character.Level, Job: job, GrowType: grow}
	res, err := owner.ApplyCouponMainQuestClear(ctx, quests, dnfquest.CouponClearInput{
		CharacterID: charIDStr,
		Eligibility: elig,
		CutoffLevel: cutoff,
		Scope:       dnfquest.CouponClearScopeMainStorySweep,
		ClearedAt:   now,
	})
	if err != nil {
		return 0, cutoff, err
	}
	allChanged := append(append([]int64(nil), res.ChangedQuestIDs...), res.ChangedLinkedSubIDs...)
	if len(allChanged) > 0 {
		_ = s.sendCommittedStorySweepSnapshots(session, character, res.PostCommitQuest, allChanged, "bot_slash_sweep")
	}
	return len(allChanged), cutoff, nil
}
