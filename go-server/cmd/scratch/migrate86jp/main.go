package main

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/text/encoding/simplifiedchinese"

	dnfcharacterdata "longheng.io/server/internal/modules/dnf/characterdata"
	dnfcharstat "longheng.io/server/internal/modules/dnf/charstat"
	dnfpvf "longheng.io/server/internal/modules/dnf/pvf"
	dnfquest "longheng.io/server/internal/modules/dnf/quest"
	dnfrepo "longheng.io/server/internal/modules/dnf/repository"
	dnfmysql "longheng.io/server/internal/modules/dnf/repository/mysql"
	dnfskill "longheng.io/server/internal/modules/dnf/skill"
	"longheng.io/server/internal/modules/dnf/signupbenefits"
	platformpvf "longheng.io/server/internal/platform/pvf"
)

const (
	itemRowSize          = 0x77
	topQualitySeed       = uint32(999999998)
	csharpPremiumHPBonus = int64(9800)
	csharpPremiumMPBonus = int64(10500)
)

var csharpDefaultHotkeySlots = []byte{
	0x02, 0x00, 0x00, 0x00, 0x03, 0x00, 0x01, 0x00, 0x4E, 0x00, 0x39, 0x00, 0x50, 0x00, 0x0D, 0x00,
	0x4C, 0x00, 0x43, 0x00, 0x41, 0x00, 0x3F, 0x00, 0x45, 0x00, 0x52, 0x00, 0x4B, 0x00, 0x55, 0x00,
	0x44, 0x00, 0x56, 0x00, 0x54, 0x00, 0x51, 0x00, 0x37, 0x00, 0x49, 0x00, 0x3A, 0x00, 0x3C, 0x00,
	0x3D, 0x00, 0x3E, 0x00, 0x47, 0x00, 0x4D, 0x00, 0x3B, 0x00, 0x48, 0x00, 0x4A, 0x00, 0x4F, 0x00,
	0x2E, 0x00, 0x2F, 0x00, 0x30, 0x00, 0x31, 0x00, 0x32, 0x00, 0x33, 0x00, 0x86, 0x00, 0x1C, 0x00,
	0x53, 0x00, 0x57, 0x00, 0x86, 0x00, 0x6C, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00,
	0x1A, 0x00, 0x46, 0x00, 0x68, 0x00, 0x69, 0x00, 0x42, 0x00, 0x1B, 0x00, 0x6A, 0x00, 0x86, 0x00,
	0x86, 0x00, 0x86, 0x00, 0x38, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00,
	0x86, 0x00, 0x86, 0x00, 0x07, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00,
	0x86, 0x00, 0x86, 0x00, 0x59, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x58, 0x00,
	0x86, 0x00, 0x5A, 0x00, 0x5B, 0x00, 0x5C, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00,
	0x1F, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x86, 0x00, 0x15, 0x00,
	0x86, 0x00, 0x18, 0x00, 0x86, 0x00,
}

type bundleFile struct {
	Accounts   []bundleAccount   `json:"accounts"`
	Characters []bundleCharacter `json:"characters"`
	Filtered   []struct {
		Owner     string `json:"owner"`
		Source    string `json:"source"`
		ItemID    int64  `json:"item_id"`
		RawItemID int64  `json:"raw_item_id"`
		Count     int64  `json:"count"`
		Reason    string `json:"reason"`
	} `json:"filtered_86jp_candidates"`
}

type bundleAccount struct {
	RowID         int               `json:"row_id"`
	LegacyID      int               `json:"legacy_account_id"`
	AccountID     string            `json:"account_id"`
	Username      string            `json:"username"`
	Password      string            `json:"password"`
	Cera          int64             `json:"cera"`
	CargoCapacity int               `json:"cargo_capacity"`
	CargoGold     int64             `json:"cargo_gold"`
	Cubes         map[string]int64  `json:"cubes"`
	CargoItems    []bundleItemEntry `json:"cargo_items"`
}

type bundleAvatarDetail struct {
	ItemID         int64  `json:"item_id"`
	ExpireDate     int64  `json:"expire_date"`
	ClearAvatarID  int64  `json:"clear_avatar_id"`
	JewelSocketHex string `json:"jewel_socket_hex"`
	Color1         int    `json:"color1"`
	Color2         int    `json:"color2"`
}

type bundleCreatureDetail struct {
	SortOrder    int    `json:"sort_order"`
	CreatureKey  int    `json:"creature_key"`
	Satiety      int    `json:"satiety"`
	ModeFlag     int    `json:"mode_flag"`
	Exp          int64  `json:"exp"`
	CreatureType int    `json:"creature_type"`
	Name         string `json:"name"`
}

type bundleItemEntry struct {
	ItemUID       int64                 `json:"item_uid"`
	ListType      int                   `json:"list_type"`
	SlotIndex     int                   `json:"slot_index"`
	Kind          int                   `json:"kind"`
	ItemID        int64                 `json:"item_id"`
	Value         int64                 `json:"value"`
	ValueU32      uint32                `json:"value_u32"`
	Attr          int                   `json:"attr"`
	Upgrade       int                   `json:"upgrade"`
	Durability    int                   `json:"durability"`
	SealFlag      int                   `json:"seal_flag"`
	Enchant       int64                 `json:"enchant"`
	AmplifyType   int                   `json:"amplify_type"`
	AmplifyValue  int                   `json:"amplify_value"`
	ExpireTime    uint32                `json:"expire_time"`
	ForgingLevel  int                   `json:"forging_level"`
	AvatarDetail  *bundleAvatarDetail   `json:"avatar_detail,omitempty"`
	Creature      *bundleCreatureDetail `json:"creature_detail,omitempty"`
}

type bundleActiveQuest struct {
	Slot         int   `json:"slot"`
	QuestID      int64 `json:"quest_id"`
	TriggerValue int64 `json:"trigger_value"`
}

type bundleCharacter struct {
	CharacterID     string              `json:"character_id"`
	NumericID       int                 `json:"numeric_id"`
	AccountID       string              `json:"account_id"`
	SlotIndex       int                 `json:"slot_index"`
	Name            string              `json:"name"`
	Job             int                 `json:"job"`
	GrowType        int                 `json:"grow_type"`
	Level           int                 `json:"level"`
	Exp             int64               `json:"exp"`
	TownID          int64               `json:"town_id"`
	Gold            int64               `json:"gold"`
	Coin            int64               `json:"coin"`
	PayCoin         int64               `json:"pay_coin"`
	ExpertJobType   int64               `json:"expert_job_type"`
	ExpertJobExp    int64               `json:"expert_job_exp"`
	Items           []bundleItemEntry   `json:"items"`
	CompletedQuests []int64             `json:"completed_quests"`
	ActiveQuests    []bundleActiveQuest `json:"active_quests"`
}

type pvfItemMeta struct {
	ItemID        int64
	Kind          string // "equipment", "avatar", "stackable"
	PVFPath       string
	Name          string
	PVFType       string
	MaxDurability uint16
	StackLimit    int64
	Doc           *dnfpvf.Document
}

type modelLayer struct {
	Key    uint16
	Name   string
	Script string
}

type pvfCatalog struct {
	archive      *platformpvf.Archive
	equipPaths   map[int64]string
	stackPaths   map[int64]string
	itemCache    map[int64]*pvfItemMeta
	quests       *dnfquest.Catalog
	charStats    *dnfcharstat.Table
	skills       *dnfskill.Table
	jobTags      map[byte]string
	starterEquip map[byte][]starterEquipItem
	starterSkill map[byte][]starterSkillItem
}

type starterEquipItem struct {
	Slot       int16
	ItemID     int64
	Durability uint16
	PVFPath    string
	Layers     []modelLayer
}

type starterSkillItem struct {
	SkillID int64
	Level   int
}

func loadPVFCatalog(ctx context.Context, path string) (*pvfCatalog, error) {
	archive, err := platformpvf.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open PVF: %w", err)
	}
	parseListMap := func(listPath, prefix string) (map[int64]string, error) {
		txt, e := archive.ReadText(listPath)
		if e != nil {
			return nil, e
		}
		doc, e := dnfpvf.Parse(listPath, txt)
		if e != nil {
			return nil, e
		}
		m := make(map[int64]string, 70000)
		for _, entry := range dnfpvf.ParseList(doc) {
			if entry.ID <= 0 || strings.TrimSpace(entry.Path) == "" {
				continue
			}
			if _, ok := m[entry.ID]; !ok {
				p := strings.TrimPrefix(strings.TrimSpace(entry.Path), "/")
				if !strings.HasPrefix(strings.ToLower(p), prefix+"/") {
					p = prefix + "/" + p
				}
				m[entry.ID] = p
			}
		}
		return m, nil
	}
	eqMap, err := parseListMap("equipment/equipment.lst", "equipment")
	if err != nil {
		return nil, fmt.Errorf("parse equipment.lst: %w", err)
	}
	stMap, err := parseListMap("stackable/stackable.lst", "stackable")
	if err != nil {
		return nil, fmt.Errorf("parse stackable.lst: %w", err)
	}
	qIndex, err := dnfpvf.Build(ctx, archive, dnfpvf.BuildOptions{Lists: []string{dnfquest.DefaultList, dnfskill.DefaultList}})
	if err != nil {
		return nil, fmt.Errorf("build quest/skill PVF index: %w", err)
	}
	quests, err := dnfquest.Load(ctx, qIndex)
	if err != nil {
		return nil, fmt.Errorf("load quest catalog: %w", err)
	}
	skills, err := dnfskill.Load(ctx, qIndex, dnfskill.Options{})
	if err != nil {
		return nil, fmt.Errorf("load skill catalog: %w", err)
	}
	charStats, err := dnfcharstat.Load(ctx, archive, dnfcharstat.Options{})
	if err != nil {
		return nil, fmt.Errorf("load charstat catalog: %w", err)
	}

	cat := &pvfCatalog{
		archive:      archive,
		equipPaths:   eqMap,
		stackPaths:   stMap,
		itemCache:    make(map[int64]*pvfItemMeta),
		quests:       quests,
		charStats:    charStats,
		skills:       skills,
		jobTags:      make(map[byte]string),
		starterEquip: make(map[byte][]starterEquipItem),
		starterSkill: make(map[byte][]starterSkillItem),
	}
	if err := cat.loadCharacterDefaults(); err != nil {
		return nil, err
	}
	return cat, nil
}

func (c *pvfCatalog) readDoc(rel string) (*dnfpvf.Document, string, error) {
	txt, err := c.archive.ReadText(rel)
	if err != nil {
		return nil, "", err
	}
	doc, err := dnfpvf.Parse(rel, txt)
	return doc, rel, err
}

func (c *pvfCatalog) lookupItem(itemID int64) (*pvfItemMeta, bool) {
	if itemID <= 0 {
		return nil, false
	}
	if cached, ok := c.itemCache[itemID]; ok {
		return cached, cached != nil
	}
	if p, ok := c.equipPaths[itemID]; ok {
		doc, resolved, err := c.readDoc(p)
		if err == nil {
			name, _ := doc.Text("name")
			pvfType, _ := doc.Text("equipment type")
			dur, _ := doc.Int("durability")
			if dur <= 0 {
				dur = 35
			}
			if dur > 65535 {
				dur = 65535
			}
			kind := "equipment"
			if strings.Contains(strings.ToLower(pvfType), "avatar") {
				kind = "avatar"
			}
			meta := &pvfItemMeta{
				ItemID:        itemID,
				Kind:          kind,
				PVFPath:       resolved,
				Name:          name,
				PVFType:       strings.TrimSpace(pvfType),
				MaxDurability: uint16(dur),
				StackLimit:    1,
				Doc:           doc,
			}
			c.itemCache[itemID] = meta
			return meta, true
		}
	}
	if p, ok := c.stackPaths[itemID]; ok {
		doc, resolved, err := c.readDoc(p)
		if err == nil {
			name, _ := doc.Text("name")
			pvfType, _ := doc.Text("stackable type")
			limit, _ := doc.Int("stack limit")
			if limit <= 0 {
				limit = 1000
			}
			meta := &pvfItemMeta{
				ItemID:     itemID,
				Kind:       "stackable",
				PVFPath:    resolved,
				Name:       name,
				PVFType:    strings.TrimSpace(pvfType),
				StackLimit: limit,
				Doc:        doc,
			}
			c.itemCache[itemID] = meta
			return meta, true
		}
	}
	c.itemCache[itemID] = nil
	return nil, false
}

var starterEquipRE = regexp.MustCompile(`(?i)\[([A-Za-z_][A-Za-z0-9_\s]*)\]\x60?\s*([0-9]+)`)

func (c *pvfCatalog) loadCharacterDefaults() error {
	listTxt, err := c.archive.ReadText("character/character.lst")
	if err != nil {
		return err
	}
	listDoc, err := dnfpvf.Parse("character/character.lst", listTxt)
	if err != nil {
		return err
	}
	slotMap := map[string]int16{"weapon": 11, "coat": 13, "pants": 15}
	for _, entry := range dnfpvf.ParseList(listDoc) {
		if entry.ID < 0 || entry.ID > 255 || strings.TrimSpace(entry.Path) == "" {
			continue
		}
		job := byte(entry.ID)
		p := strings.TrimPrefix(strings.TrimSpace(entry.Path), "/")
		if !strings.HasPrefix(strings.ToLower(p), "character/") {
			p = "character/" + p
		}
		chrTxt, err := c.archive.ReadText(p)
		if err != nil {
			continue
		}
		chrDoc, err := dnfpvf.Parse(p, chrTxt)
		if err != nil {
			continue
		}
		jobTag, _ := chrDoc.Text("job")
		c.jobTags[job] = strings.TrimSpace(jobTag)

		// Starter equipment
		lower := strings.ToLower(chrTxt)
		if start := strings.Index(lower, "[create equipment list]"); start >= 0 {
			sec := chrTxt[start:]
			if end := strings.Index(lower[start:], "[/create equipment list]"); end >= 0 {
				sec = chrTxt[start : start+end]
			}
			for _, m := range starterEquipRE.FindAllStringSubmatch(sec, -1) {
				slotName := strings.ToLower(strings.Join(strings.Fields(m[1]), " "))
				slot, want := slotMap[slotName]
				if !want {
					continue
				}
				iid, _ := strconv.ParseInt(m[2], 10, 64)
				if meta, ok := c.lookupItem(iid); ok {
					c.starterEquip[job] = append(c.starterEquip[job], starterEquipItem{
						Slot:       slot,
						ItemID:     iid,
						Durability: meta.MaxDurability,
						PVFPath:    meta.PVFPath,
						Layers:     parseModelLayers(meta.Doc, jobTag),
					})
				}
			}
		}

		// Starter skills
		inside := false
		for _, sec := range chrDoc.Sections {
			nm := strings.ToLower(strings.TrimSpace(sec.Name))
			if nm == "initial value" {
				inside = true
				continue
			}
			if nm == "/initial value" {
				break
			}
			if inside && nm == "skill" && sec.Start >= 0 && sec.End <= len(chrDoc.Tokens) {
				var vals []int64
				for _, tok := range chrDoc.Tokens[sec.Start:sec.End] {
					if tok.Kind == dnfpvf.TokenInt {
						vals = append(vals, tok.Int)
					}
				}
				for i := 0; i+1 < len(vals); i += 2 {
					sid, slv := vals[i], int(vals[i+1])
					if sid > 0 && sid <= 0xffff && slv > 0 {
						if _, ok := c.skills.Find(job, uint16(sid)); ok {
							c.starterSkill[job] = append(c.starterSkill[job], starterSkillItem{SkillID: sid, Level: slv})
						}
					}
				}
				break
			}
		}
	}
	return nil
}

func parseModelLayers(doc *dnfpvf.Document, jobTag string) []modelLayer {
	if doc == nil || strings.TrimSpace(jobTag) == "" {
		return nil
	}
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(s)), " ")) }
	firstText := func(sec dnfpvf.Section) string {
		for _, t := range doc.Tokens[sec.Start:sec.End] {
			if t.Kind == dnfpvf.TokenString || t.Kind == dnfpvf.TokenIdent {
				return strings.TrimSpace(t.Value)
			}
		}
		return ""
	}
	wantJob := norm(jobTag)
	var out []modelLayer
	active := false
	for idx, sec := range doc.Sections {
		switch norm(sec.Name) {
		case "animation job":
			active = norm(firstText(sec)) == wantJob
		case "layer variation":
			if !active {
				continue
			}
			var l modelLayer
			for _, t := range doc.Tokens[sec.Start:sec.End] {
				if t.Kind == dnfpvf.TokenInt && l.Key == 0 && t.Int > 0 && t.Int <= 0xffff {
					l.Key = uint16(t.Int)
				} else if (t.Kind == dnfpvf.TokenString || t.Kind == dnfpvf.TokenIdent) && l.Name == "" {
					l.Name = strings.TrimSpace(t.Value)
				}
			}
			if l.Key == 0 || l.Name == "" {
				continue
			}
			if idx+1 < len(doc.Sections) && norm(doc.Sections[idx+1].Name) == "equipment ani script" {
				l.Script = firstText(doc.Sections[idx+1])
			}
			out = append(out, l)
		}
	}
	return out
}

func buildStack77(listType byte, slot int16, it bundleItemEntry, meta *pvfItemMeta) (dnfrepo.ItemStack, error) {
	raw := make([]byte, itemRowSize)
	binary.LittleEndian.PutUint16(raw[0x00:0x02], uint16(slot))
	binary.LittleEndian.PutUint32(raw[0x02:0x06], uint32(meta.ItemID))

	extra := map[string]string{
		"source":    "codex_86jp_to_90cn_migration",
		"item_name": meta.Name,
		"item_kind": meta.Kind,
		"pvf_path":  meta.PVFPath,
	}
	count := int64(1)

	switch {
	case listType == 7: // Pet
		ckey := uint32(it.Value)
		if it.Creature != nil && it.Creature.CreatureKey > 0 {
			ckey = uint32(it.Creature.CreatureKey)
		}
		binary.LittleEndian.PutUint32(raw[0x06:0x0A], ckey)
		extra["equipment_type"] = meta.PVFType
		extra["creature_serial_or_handle"] = strconv.FormatUint(uint64(ckey), 10)
		extra["serial"] = strconv.FormatUint(uint64(ckey), 10)
		extra["value_a"] = "0"

	case listType == 1 || meta.Kind == "avatar": // Avatar
		binary.LittleEndian.PutUint32(raw[0x06:0x0A], 0)
		ability := uint16(0)
		if it.Durability > 0 && it.Durability <= 65535 {
			ability = uint16(it.Durability)
		}
		raw[0x0A] = 0
		binary.LittleEndian.PutUint16(raw[0x0B:0x0D], ability)
		extra["item_kind"] = "avatar"
		extra["equipment_type"] = meta.PVFType
		extra["ext_data0"] = strconv.Itoa(int(ability))
		if it.AvatarDetail != nil {
			if strings.TrimSpace(it.AvatarDetail.JewelSocketHex) != "" {
				extra["avatar_socket_data"] = it.AvatarDetail.JewelSocketHex
				extra["jewel_socket"] = it.AvatarDetail.JewelSocketHex
			}
		}

	case meta.Kind == "equipment": // Ordinary Equipment (bag/worn/cargo)
		seed := it.ValueU32
		if seed == 0 || seed == 1 {
			seed = topQualitySeed
		}
		binary.LittleEndian.PutUint32(raw[0x06:0x0A], seed)
		upg := byte(it.Upgrade & 0x1F)
		raw[0x0A] = upg
		dur := meta.MaxDurability
		if it.Durability > 0 && it.Durability <= 65535 {
			dur = uint16(it.Durability)
		}
		binary.LittleEndian.PutUint16(raw[0x0B:0x0D], dur)
		extra["equipment_type"] = meta.PVFType
		extra["durability"] = strconv.Itoa(int(dur))
		extra["max_durability"] = strconv.Itoa(int(meta.MaxDurability))
		extra["quality_seed"] = strconv.FormatUint(uint64(seed), 10)
		extra["seal_flag"] = "0"
		if upg > 0 {
			u := strconv.Itoa(int(upg))
			extra["ext_data0"] = u
			extra["packed_flag_byte"] = u
			extra["reinforce"] = u
			extra["upgrade_level"] = u
		}
		if it.AmplifyType > 0 && it.AmplifyValue > 0 {
			raw[0x13] = byte(it.AmplifyType)
			binary.LittleEndian.PutUint16(raw[0x14:0x16], uint16(it.AmplifyValue))
			at := strconv.Itoa(it.AmplifyType)
			av := strconv.Itoa(it.AmplifyValue)
			for _, k := range []string{"amplify_type", "amplification_type", "byte_13", "value_13", "value_c"} {
				extra[k] = at
			}
			for _, k := range []string{"amplify_value", "amplification_value", "marker_16", "marker16", "value_d"} {
				extra[k] = av
			}
		}
		if it.ForgingLevel > 0 && it.ForgingLevel <= 8 {
			raw[0x57] = byte(it.ForgingLevel)
			extra["byte_57"] = strconv.Itoa(it.ForgingLevel)
			extra["forging_level"] = strconv.Itoa(it.ForgingLevel)
		}

	default: // Stackable
		count = it.Value
		if count <= 0 {
			count = 1
		}
		if meta.StackLimit > 0 && count > meta.StackLimit && listType != 0 {
			count = meta.StackLimit
		}
		binary.LittleEndian.PutUint32(raw[0x06:0x0A], uint32(count))
		binary.LittleEndian.PutUint32(raw[0x0E:0x12], uint32(meta.ItemID))
		extra["stackable_type"] = meta.PVFType
		extra["stack_limit"] = strconv.FormatInt(meta.StackLimit, 10)
		cs := strconv.FormatInt(count, 10)
		extra["amount"] = cs
		extra["amount_or_count"] = cs
		extra["count"] = cs
		extra["value_a"] = strconv.FormatInt(meta.ItemID, 10)
	}

	return dnfrepo.ItemStack{
		ItemID:   meta.ItemID,
		Count:    count,
		Bind:     false,
		RawEntry: raw,
		Extra:    extra,
	}, nil
}

func defaultCharacterStatsMap() map[string]int64 {
	stats := map[string]int64{
		"grow_type":              0,
		"exp":                    0,
		"ex_equip_slot_stat":     0,
		"bonus_sp":               0,
		"bonus_tp":               0,
		"pvp_grade":              0,
		"pvp_rating_grade":       0,
		"user_state":             0,
		"tutorial_completed":     1,
		"gold":                   0,
		"coin":                   0,
		"town_id":                38,
		"area_id":                1,
		"pos_x":                  450,
		"pos_y":                  234,
		"direction":              5,
		"area_state":             3,
		"delete_flag":            0,
		"fatigue":                156,
		"fatigue_limit":          156,
		"pc_room_id":             0x00010001,
		"user_state_bits":        3,
		"return_user_flag":       1,
		"channel_id":             2,
		"stat_level":             100,
		"stat_block_marker":      83,
		"skill_tree_index":       -1,
		"create_option_len":      0,
		dnfrepo.CharacterStoryDigestLastLevelStatKey:        1,
		dnfrepo.CharacterStoryDigestMigrationVersionStatKey: int64(dnfrepo.CurrentCharacterStoryDigestMigrationVersion),
	}
	for i := 0; i < 64; i++ {
		stats[fmt.Sprintf("create_option_byte_%02d", i)] = 0
	}
	for i := 0; i < 18; i++ {
		stats[fmt.Sprintf("active_status_resistance_%02d", i)] = 0
	}
	return stats
}

func buildDefaultSettings(characterID string, job byte, now time.Time) []dnfrepo.SettingsRecord {
	container := dnfrepo.SettingsRecord{
		Scope: dnfrepo.CharacterContainerStateScope(characterID),
		Values: map[string]string{
			"source":                         "current_exe_86jp_op13_container_state",
			"main_list_type":                 "0",
			"main_list_param16":              "24",
			"avatar_list_type":               "1",
			"avatar_list_param16":            "56",
			"personal_cargo_list_type":       "2",
			"personal_cargo_list_param16":    "152",
			"avatar_unknown_fixed30":         strconv.Itoa(0x00001E00),
			"avatar_unknown_fixed4":          strconv.Itoa(0x0400),
			"revive_coin_item_id":            "1",
			"revive_coin_wallet_slot":        "1",
			"account_cargo_selection_key":    "0",
			"account_cargo_item_count":       "0",
			"account_cargo_value32":          "0",
			"account_cargo_create_on_signup": "false",
		},
		UpdatedAt: now,
	}
	initValues := map[string]string{"source": "csharp_SeedNewCharacterStructuredData"}
	for _, b := range []struct {
		noti int
		occ  int
		data []byte
	}{
		{0x0035, 0, make([]byte, 13)},
		{0x0077, 0, []byte{0x00}},
		{0x0111, 0, make([]byte, 8)},
		{0x019F, 0, []byte{0x00, 0x00}},
		{0x0300, 0, []byte{0x00, 0x00}},
		{0x0357, 0, []byte{0x7B, 0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}},
		{0x03D8, 0, make([]byte, 204)},
		{0x0077, 1, []byte{0x00}},
	} {
		pfx := fmt.Sprintf("noti_%04x_occurrence_%d_", b.noti, b.occ)
		initValues[pfx+"hex"] = hex.EncodeToString(b.data)
		initValues[pfx+"len"] = strconv.Itoa(len(b.data))
	}
	initBodies := dnfrepo.SettingsRecord{
		Scope:     "character:" + characterID + ":init_bodies",
		Values:    initValues,
		UpdatedAt: now,
	}
	hotkeys := dnfrepo.SettingsRecord{
		Scope: "character:" + characterID + ":hotkeys",
		Values: map[string]string{
			"source":                    "csharp_account_settings_default_hotkey_slots",
			"job":                       strconv.Itoa(int(job)),
			"key_type":                  "0",
			"slot_count":                strconv.Itoa(len(csharpDefaultHotkeySlots) / 2),
			"account_scoped_slot_count": "1",
			"slots_hex":                 hex.EncodeToString(csharpDefaultHotkeySlots),
		},
		UpdatedAt: now,
	}
	return []dnfrepo.SettingsRecord{container, initBodies, hotkeys}
}

func main() {
	pvfPath := flag.String("pvf", "", "path to 90CN V221 Script.pvf")
	bundlePath := flag.String("bundle", "", "path to migration_bundle.json")
	dsn := flag.String("dsn", "", "MySQL DSN for dnf_local (required when --apply)")
	apply := flag.Bool("apply", false, "write migrated accounts and characters into MariaDB")
	flag.Parse()

	if *pvfPath == "" || *bundlePath == "" {
		fmt.Fprintln(os.Stderr, "usage: migrate86jp --pvf <Script.pvf> --bundle <migration_bundle.json> [--dsn <dsn> --apply]")
		os.Exit(2)
	}
	ctx := context.Background()
	rawBundle, err := os.ReadFile(*bundlePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "read bundle:", err)
		os.Exit(1)
	}
	var bundle bundleFile
	if err := json.Unmarshal(rawBundle, &bundle); err != nil {
		fmt.Fprintln(os.Stderr, "parse bundle:", err)
		os.Exit(1)
	}
	cat, err := loadPVFCatalog(ctx, *pvfPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "load PVF:", err)
		os.Exit(1)
	}
	fmt.Printf("Loaded 90CN V221 PVF (sha256=%s, equip=%d, stack=%d)\n",
		cat.archive.Snapshot().Checksum, len(cat.equipPaths), len(cat.stackPaths))

	// Check how many filtered_86jp_candidates actually exist in 90CN PVF!
	rescuedCandidates := 0
	seenCand := map[string]bool{}
	for _, fc := range bundle.Filtered {
		if fc.Reason == "missing_in_86jp_pvf" && fc.Count > 0 && fc.Count <= 10000 {
			key := fmt.Sprintf("%s:%d", fc.Owner, fc.RawItemID)
			if !seenCand[key] {
				if meta, ok := cat.lookupItem(fc.RawItemID); ok {
					seenCand[key] = true
					rescuedCandidates++
					fmt.Printf("  [90CN-native item spotted] owner=%s item=%d (%s, kind=%s, type=%s) count=%d\n",
						fc.Owner, fc.RawItemID, meta.Name, meta.Kind, meta.PVFType, fc.Count)
				}
			}
		}
	}
	fmt.Printf("90CN-native candidates spotted in historical logs: %d\n", rescuedCandidates)

	now := time.Now().UTC().Truncate(time.Microsecond)
	var db *sql.DB
	var repos dnfrepo.Group
	if *apply {
		if *dsn == "" {
			fmt.Fprintln(os.Stderr, "--apply requires --dsn")
			os.Exit(2)
		}
		db, err = sql.Open("mysql", *dsn)
		if err != nil {
			fmt.Fprintln(os.Stderr, "open mysql:", err)
			os.Exit(1)
		}
		defer db.Close()
		if err := db.PingContext(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "ping mysql:", err)
			os.Exit(1)
		}
		repos, err = dnfmysql.NewMySQLGroupFromDB(db, dnfmysql.MySQLGroupOptions{
			TablePrefix: "dnf",
			DatabasePlan: dnfrepo.DatabasePlan{
				WriteDatabases: []string{"dnf_local"},
				ReadDatabases:  []string{"dnf_local"},
			},
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "init repository group:", err)
			os.Exit(1)
		}
	}

	validCargo, skippedCargo := 0, 0
	accountInvByID := make(map[string]dnfrepo.AccountInventoryRecord)
	accountRecByID := make(map[string]dnfrepo.AccountRecord)

	for _, acc := range bundle.Accounts {
		metaMap := map[string]string{"source": "dnfbridge"}
		if acc.Cera > 0 {
			metaMap["account_cera"] = strconv.FormatInt(acc.Cera, 10)
		}
		if acc.CargoCapacity > 0 {
			metaMap["account_cargo_created"] = "true"
			metaMap["account_cargo_level"] = strconv.Itoa(acc.CargoCapacity)
			metaMap["account_cargo_gold"] = strconv.FormatInt(acc.CargoGold, 10)
		}
		accountRecByID[acc.AccountID] = dnfrepo.AccountRecord{
			AccountID: acc.AccountID,
			State:     "active",
			Metadata:  metaMap,
			CreatedAt: now,
			UpdatedAt: now,
		}
		slots := make(map[string]dnfrepo.ItemStack)
		// Shared crystal cubes -> 0:354..0:359
		cubeIDs := make([]int64, 0, len(acc.Cubes))
		for k, cnt := range acc.Cubes {
			id, _ := strconv.ParseInt(k, 10, 64)
			if id > 0 && cnt > 0 {
				cubeIDs = append(cubeIDs, id)
			}
		}
		sort.Slice(cubeIDs, func(i, j int) bool { return cubeIDs[i] < cubeIDs[j] })
		for _, cid := range cubeIDs {
			cnt := acc.Cubes[strconv.FormatInt(cid, 10)]
			slot, ok := dnfrepo.AccountWarehouseSlotForItem(cid)
			meta, mOK := cat.lookupItem(cid)
			if ok && mOK {
				st, _ := buildStack77(0, slot, bundleItemEntry{ItemID: cid, Value: cnt}, meta)
				slots[dnfrepo.AccountSharedInventorySlotKey(slot)] = st
			}
		}
		// Account cargo items -> 12:<slot>
		for _, ci := range acc.CargoItems {
			meta, ok := cat.lookupItem(ci.ItemID)
			if !ok {
				skippedCargo++
				fmt.Printf("  [skip cargo] acc=%s slot=%d item=%d missing in 90CN PVF\n", acc.Username, ci.SlotIndex, ci.ItemID)
				continue
			}
			st, _ := buildStack77(12, int16(ci.SlotIndex), ci, meta)
			slots[fmt.Sprintf("12:%d", ci.SlotIndex)] = st
			validCargo++
		}
		accountInvByID[acc.AccountID] = dnfrepo.AccountInventoryRecord{
			AccountID: acc.AccountID,
			Slots:     slots,
			UpdatedAt: now,
		}
	}

	validItems, skippedItems := 0, 0
	validQuestsDone, skippedQuestsDone := 0, 0
	validQuestsAct, skippedQuestsAct := 0, 0
	creations := make([]dnfcharacterdata.Creation, 0, len(bundle.Characters))

	for _, ch := range bundle.Characters {
		jobByte := byte(ch.Job)
		stats := defaultCharacterStatsMap()
		stats["coin"] = ch.Coin
		if v, err := cat.charStats.Compute(jobByte, 0, 1); err == nil {
			v.HPMax += csharpPremiumHPBonus
			v.MPMax += csharpPremiumMPBonus
			stats["stat_hp_max"] = v.HPMax
			stats["stat_mp_max"] = v.MPMax
			stats["stat_strength"] = v.Strength
			stats["stat_intelligence"] = v.Intelligence
			stats["stat_vitality"] = v.Vitality
			stats["stat_spirit"] = v.Spirit
			stats["stat_physical_attack"] = v.PhysicalAttack
			stats["stat_physical_defense"] = v.PhysicalDefense
			stats["stat_magical_attack"] = v.MagicalAttack
			stats["stat_magical_defense"] = v.MagicalDefense
			stats["stat_independent_attack"] = v.IndependentAttack
			stats["stat_fire_resistance"] = v.FireResistance
			stats["stat_water_resistance"] = v.WaterResistance
			stats["stat_dark_resistance"] = v.DarkResistance
			stats["stat_light_resistance"] = v.LightResistance
			stats["stat_inventory_limit"] = v.InventoryLimit
			stats["stat_hp_regen_speed"] = v.HPRegenSpeed
			stats["stat_mp_regen_speed"] = v.MPRegenSpeed
			stats["stat_move_speed"] = v.MoveSpeed
			stats["stat_attack_speed"] = v.AttackSpeed
			stats["stat_cast_speed"] = v.CastSpeed
			stats["stat_hit_recovery"] = v.HitRecovery
			stats["stat_jump_power"] = v.JumpPower
			stats["stat_weight"] = v.Weight
		}

		coinCount := ch.Coin
		if coinCount < 0 {
			coinCount = 0
		}
		inv := dnfrepo.InventoryRecord{
			CharacterID: ch.CharacterID,
			Slots: map[string]dnfrepo.ItemStack{
				"0:1": {
					ItemID: 1,
					Count:  coinCount,
					Extra: map[string]string{
						"source":          "csharp_revive_coin_wallet_slot",
						"item_kind":       "stackable",
						"amount_or_count": strconv.FormatInt(coinCount, 10),
						"count":           strconv.FormatInt(coinCount, 10),
						"value_a":         "0",
						"durability":      "0",
						"marker_16":       "0",
					},
				},
			},
			Warehouse: map[string]dnfrepo.ItemStack{},
			UpdatedAt: now,
		}
		eq := dnfrepo.EquipmentRecord{
			CharacterID: ch.CharacterID,
			Entries:     map[string]dnfrepo.EquipmentEntry{},
			UpdatedAt:   now,
		}
		petRec := dnfrepo.PetRecord{
			CharacterID: ch.CharacterID,
			Entries:     map[string]dnfrepo.PetEntry{},
			UpdatedAt:   now,
		}

		for _, it := range ch.Items {
			meta, ok := cat.lookupItem(it.ItemID)
			if !ok {
				skippedItems++
				fmt.Printf("  [skip item] char=%s(%s) list=%d slot=%d item=%d missing in 90CN PVF\n",
					ch.Name, ch.CharacterID, it.ListType, it.SlotIndex, it.ItemID)
				continue
			}
			// Route any cube fragments or souls straight into AccountInventory!
			if fixedSlot, isShared := dnfrepo.AccountWarehouseSlotForItem(it.ItemID); isShared {
				accInv := accountInvByID[ch.AccountID]
				key := dnfrepo.AccountSharedInventorySlotKey(fixedSlot)
				prev := accInv.Slots[key].Count
				st, _ := buildStack77(0, fixedSlot, bundleItemEntry{ItemID: it.ItemID, Value: prev + it.Value}, meta)
				accInv.Slots[key] = st
				accountInvByID[ch.AccountID] = accInv
				validItems++
				continue
			}
			switch it.ListType {
			case 0, 1:
				st, _ := buildStack77(byte(it.ListType), int16(it.SlotIndex), it, meta)
				inv.Slots[fmt.Sprintf("%d:%d", it.ListType, it.SlotIndex)] = st
				validItems++
			case 2:
				st, _ := buildStack77(2, int16(it.SlotIndex), it, meta)
				inv.Warehouse[fmt.Sprintf("2:%d", it.SlotIndex)] = st
				validItems++
			case 3:
				st, _ := buildStack77(3, int16(it.SlotIndex), it, meta)
				for idx, layer := range parseModelLayers(meta.Doc, cat.jobTags[jobByte]) {
					pfx := "model_layer_" + strconv.Itoa(idx) + "_"
					st.Extra[pfx+"key"] = strconv.Itoa(int(layer.Key))
					st.Extra[pfx+"name"] = layer.Name
					if layer.Script != "" {
						st.Extra[pfx+"script"] = layer.Script
					}
					st.Extra["model_layer_count"] = strconv.Itoa(idx + 1)
				}
				eq.Entries[strconv.Itoa(it.SlotIndex)] = dnfrepo.EquipmentEntry{
					SlotIndex: int16(it.SlotIndex),
					ItemID:    st.ItemID,
					Bind:      st.Bind,
					RawEntry:  st.RawEntry,
					Extra:     st.Extra,
				}
				validItems++
			case 7:
				if it.Creature == nil {
					skippedItems++
					continue
				}
				st, _ := buildStack77(7, int16(it.SlotIndex), it, meta)
				inv.Slots[fmt.Sprintf("7:%d", it.SlotIndex)] = st
				ckeyStr := strconv.Itoa(it.Creature.CreatureKey)
				var nameRaw []byte
				if it.Creature.Name != "" {
					if enc, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte(it.Creature.Name)); err == nil {
						nameRaw = enc
					}
				}
				satiety := byte(100)
				if it.Creature.Satiety >= 0 && it.Creature.Satiety <= 255 {
					satiety = byte(it.Creature.Satiety)
				}
				petRec.Entries[ckeyStr] = dnfrepo.PetEntry{
					PetKey:          ckeyStr,
					CreatureKey:     uint32(it.Creature.CreatureKey),
					ItemID:          it.ItemID,
					SourceListType:  7,
					SourceSlotIndex: int16(it.SlotIndex),
					Name:            it.Creature.Name,
					NameRaw:         nameRaw,
					Satiety:         satiety,
					ModeFlag:        byte(it.Creature.ModeFlag),
					Level:           1,
					Exp:             it.Creature.Exp,
					TailFlag:        byte(it.Creature.CreatureType),
				}
				validItems++
			}
		}

		// Rescue 90CN-native item 490700181 (夏日盛晴狂欢称号自选礼盒 x1) for cid=1 (开朗的米琪罗) into free consumable slot 0:83
		if ch.CharacterID == "1" {
			if _, used := inv.Slots["0:83"]; !used {
				if meta, ok := cat.lookupItem(490700181); ok {
					st, _ := buildStack77(0, 83, bundleItemEntry{ListType: 0, SlotIndex: 83, ItemID: 490700181, Value: 1}, meta)
					inv.Slots["0:83"] = st
					validItems++
					fmt.Printf("  [rescued 90CN item] cid=1 (%s) slot=0:83 item=490700181 (%s) x1\n", ch.Name, meta.Name)
				}
			}
		}

		// If character had 0 worn equipment, seed PVF starter weapon/coat/pants so sprite renders cleanly!
		if len(eq.Entries) == 0 {
			for _, se := range cat.starterEquip[jobByte] {
				meta, ok := cat.lookupItem(se.ItemID)
				if !ok {
					continue
				}
				st, _ := buildStack77(3, se.Slot, bundleItemEntry{
					ListType: 3, SlotIndex: int(se.Slot), ItemID: se.ItemID, ValueU32: 1, Durability: int(se.Durability),
				}, meta)
				for idx, layer := range se.Layers {
					pfx := "model_layer_" + strconv.Itoa(idx) + "_"
					st.Extra[pfx+"key"] = strconv.Itoa(int(layer.Key))
					st.Extra[pfx+"name"] = layer.Name
					if layer.Script != "" {
						st.Extra[pfx+"script"] = layer.Script
					}
					st.Extra["model_layer_count"] = strconv.Itoa(idx + 1)
				}
				eq.Entries[strconv.Itoa(int(se.Slot))] = dnfrepo.EquipmentEntry{
					SlotIndex: se.Slot,
					ItemID:    se.ItemID,
					RawEntry:  st.RawEntry,
					Extra:     st.Extra,
				}
			}
		}

		// Starter skills at Lv1 (PurpleMagic level-operations + profession-operations will then promote to full Lv55..85 + awakening!)
		skillMap := make(map[int64]dnfrepo.SkillState)
		for _, sk := range cat.starterSkill[jobByte] {
			skillMap[sk.SkillID] = dnfrepo.SkillState{Level: sk.Level, Enabled: true}
		}
		skillRec := dnfrepo.SkillRecord{
			CharacterID: ch.CharacterID,
			Skills:      skillMap,
			Points:      dnfrepo.SkillPointState{SyncedLevel: 1},
			Cooldowns:   map[int64]time.Time{},
			UpdatedAt:   now,
		}

		// Quests (strictly validated against 90CN PVF quest catalog!)
		qStates := make(map[int64]dnfrepo.QuestState)
		qProg := make(map[int64]dnfrepo.QuestState)
		for _, qid := range ch.CompletedQuests {
			if _, ok := cat.quests.Find(qid); ok {
				qStates[qid] = dnfrepo.QuestState{Status: "completed", UpdatedAt: now}
				validQuestsDone++
			} else {
				skippedQuestsDone++
			}
		}
		for _, aq := range ch.ActiveQuests {
			if _, already := qStates[aq.QuestID]; already {
				continue
			}
			if _, ok := cat.quests.Find(aq.QuestID); ok {
				st := dnfrepo.QuestState{Status: "accepted", ProgressValue: aq.TriggerValue, UpdatedAt: now}
				qStates[aq.QuestID] = st
				qProg[aq.QuestID] = st
				validQuestsAct++
			} else {
				skippedQuestsAct++
			}
		}

		// Unlock 90CN special equipment slots (0x01 support Lv60+/slot 21, 0x02 magic stone Lv65+/slot 22, 0x10 earring Lv90+)
		var exSlotMask int64
		_, hasSlot21 := eq.Entries["21"]
		_, hasSlot22 := eq.Entries["22"]
		if ch.Level >= 60 || hasSlot21 {
			exSlotMask |= int64(dnfquest.ExEquipSlotSupport)
			for _, qid := range cat.quests.QuestIDsBySlotExpansionIndex(0) {
				qStates[qid] = dnfrepo.QuestState{Status: "completed", UpdatedAt: now}
				delete(qProg, qid)
			}
		}
		if ch.Level >= 65 || hasSlot22 {
			exSlotMask |= int64(dnfquest.ExEquipSlotMagicStone)
			for _, qid := range cat.quests.QuestIDsBySlotExpansionIndex(1) {
				qStates[qid] = dnfrepo.QuestState{Status: "completed", UpdatedAt: now}
				delete(qProg, qid)
			}
		}
		if ch.Level >= 90 {
			exSlotMask |= int64(dnfquest.ExEquipSlotEarring)
			for _, qid := range cat.quests.QuestIDsBySlotExpansionIndex(2) {
				qStates[qid] = dnfrepo.QuestState{Status: "completed", UpdatedAt: now}
				delete(qProg, qid)
			}
		}
		stats["ex_equip_slot_stat"] = exSlotMask

		questRec := dnfrepo.QuestRecord{
			CharacterID: ch.CharacterID,
			States:      qStates,
			Progress:    qProg,
			UpdatedAt:   now,
		}

		accCopy := accountRecByID[ch.AccountID]
		creations = append(creations, dnfcharacterdata.Creation{
			Account: &accCopy,
			Character: dnfrepo.CharacterRecord{
				CharacterID: ch.CharacterID,
				AccountID:   ch.AccountID,
				Slot:        ch.SlotIndex,
				Name:        ch.Name,
				Job:         strconv.Itoa(ch.Job),
				Level:       1,
				Stats:       stats,
				Location:    dnfrepo.CharacterLocation{ChannelID: 2, TownID: 38},
				CreatedAt:   now,
				UpdatedAt:   now,
			},
			Inventory: &inv,
			Equipment: &eq,
			Skill:     &skillRec,
			Quest:     &questRec,
			Pet:       &petRec,
			Settings:  buildDefaultSettings(ch.CharacterID, jobByte, now),
		})
	}

	fmt.Printf("\n=== PVF Validation Summary ===\n")
	fmt.Printf("  Accounts: %d | Cargo items valid=%d skipped=%d\n", len(bundle.Accounts), validCargo, skippedCargo)
	fmt.Printf("  Characters: %d | Char items valid=%d skipped=%d\n", len(creations), validItems, skippedItems)
	fmt.Printf("  Quests completed valid=%d skipped=%d | active valid=%d skipped=%d\n",
		validQuestsDone, skippedQuestsDone, validQuestsAct, skippedQuestsAct)

	if !*apply {
		fmt.Println("DRY-RUN complete (pass --dsn and --apply to write to MariaDB).")
		return
	}

	// 1. Seed dnf90_web_accounts + benefit_signup + registration_sources + AccountRecord + AccountInventoryRecord
	benefits, err := signupbenefits.NewStore(db, "dnf90_web_accounts")
	if err != nil {
		fmt.Fprintln(os.Stderr, "signupbenefits store:", err)
		os.Exit(1)
	}
	if err := benefits.EnsureSchema(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "signupbenefits schema:", err)
		os.Exit(1)
	}

	pwdHash, err := bcrypt.GenerateFromPassword([]byte("123"), bcrypt.DefaultCost)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bcrypt:", err)
		os.Exit(1)
	}

	for _, acc := range bundle.Accounts {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, "begin web account tx:", err)
			os.Exit(1)
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO dnf90_web_accounts (account, password_hash, account_id, created_at)
			 VALUES (?, ?, ?, ?)
			 ON DUPLICATE KEY UPDATE password_hash = VALUES(password_hash)`,
			acc.Username, string(pwdHash), acc.AccountID, now)
		if err != nil {
			tx.Rollback()
			fmt.Fprintf(os.Stderr, "insert web account %s: %v\n", acc.Username, err)
			os.Exit(1)
		}
		_, _ = tx.ExecContext(ctx,
			`INSERT IGNORE INTO dnf90_web_accounts_registration_sources (account_id, ip) VALUES (?, '127.0.0.1')`,
			acc.AccountID)
		_ = benefits.CaptureSignup(ctx, tx, acc.AccountID)
		if err := tx.Commit(); err != nil {
			fmt.Fprintf(os.Stderr, "commit web account %s: %v\n", acc.Username, err)
			os.Exit(1)
		}

		if err := repos.Account.Save(ctx, accountRecByID[acc.AccountID]); err != nil {
			fmt.Fprintf(os.Stderr, "save AccountRecord %s: %v\n", acc.AccountID, err)
			os.Exit(1)
		}
		if invRec := accountInvByID[acc.AccountID]; len(invRec.Slots) > 0 {
			if err := repos.AccountInventory.Save(ctx, invRec); err != nil {
				fmt.Fprintf(os.Stderr, "save AccountInventory %s: %v\n", acc.AccountID, err)
				os.Exit(1)
			}
		}
		fmt.Printf("  [account migrated] %s -> %s (cera=%d, cargo_cap=%d, cargo_gold=%d, shared_and_cargo_slots=%d)\n",
			acc.Username, acc.AccountID, acc.Cera, acc.CargoCapacity, acc.CargoGold, len(accountInvByID[acc.AccountID].Slots))
	}

	// 2. Create all 15 characters via dnfcharacterdata.NewCreator(repos)
	creator := dnfcharacterdata.NewCreator(repos)
	for _, cr := range creations {
		if _, exists, err := repos.Character.Load(ctx, cr.Character.CharacterID); err == nil && exists {
			fmt.Printf("  [character exists, skipping base create] cid=%s (%s)\n", cr.Character.CharacterID, cr.Character.Name)
			continue
		}
		if err := creator.Create(ctx, cr); err != nil {
			fmt.Fprintf(os.Stderr, "create character cid=%s (%s): %v\n", cr.Character.CharacterID, cr.Character.Name, err)
			os.Exit(1)
		}
		// Re-apply full AccountRecord metadata so Account.Save inside Create preserves account_cera & cargo metadata
		if err := repos.Account.Save(ctx, accountRecByID[cr.Character.AccountID]); err != nil {
			fmt.Fprintf(os.Stderr, "re-save account %s: %v\n", cr.Character.AccountID, err)
			os.Exit(1)
		}
		fmt.Printf("  [character created] cid=%s (%s) acc=%s slot=%d job=%s inv=%d eq=%d pets=%d quests=%d\n",
			cr.Character.CharacterID, cr.Character.Name, cr.Character.AccountID, cr.Character.Slot, cr.Character.Job,
			len(cr.Inventory.Slots), len(cr.Equipment.Entries), len(cr.Pet.Entries), len(cr.Quest.States))
	}

	fmt.Println("=== Stage A Migration Complete! ===")
}
