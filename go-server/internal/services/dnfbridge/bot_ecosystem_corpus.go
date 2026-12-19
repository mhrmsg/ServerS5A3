package dnfbridge

// bot_ecosystem_corpus.go fuses:
//   1. 70S2A3 nostalgic player name roster, 5-category town/megaphone chatter,
//      and "quitting scammer flash-sale" crowd dialogue;
//   2. 90JP (AradServer) 72-profession 90-cap AI tactical profiles (support vs
//      aggressive roles, heal thresholds, buff callouts, Boss tactics, and
//      Adventure Squad combat event lines);
//   3. 90CN (V221) raid/hell/market item definitions verified against Script.pvf.

type botProfessionProfile struct {
	Job           byte
	GrowType      byte
	Title         string
	IsSupport     bool
	HealThreshold int // 90JP leader heal HP% threshold (e.g. 85 for Seraphim/Saint)
	BuffCallout   string
	BossCallout   string
	HealCallout   string
	ClearCallout  string
	PreferredAPC  uint32 // Verified 90CN [summon apc] stackable item ID
}

// bot90CNProfessions covers 90CN playable base jobs and their flagship 2nd awakenings,
// including Female Priest (ATPriest=14) and Sword Ghost (Swordman growType=5).
var bot90CNProfessions = []botProfessionProfile{
	{Job: 0, GrowType: 1, Title: "剑神", IsSupport: false, BuffCallout: "破极兵刃已满，里鬼剑术准备接控！", BossCallout: "领主房交给我，万剑归宗接瞬斩！", ClearCallout: "手感不错，下一把继续闪光！", PreferredAPC: 10015717},
	{Job: 0, GrowType: 2, Title: "黑暗君主", IsSupport: true, HealThreshold: 70, BuffCallout: "绿阵紫阵已铺，暗属性减抗拉满！", BossCallout: "吉格降临，领主控制已就位！", HealCallout: "站阵里别乱跑，我开鬼影步替你挡刀！", ClearCallout: "冥炎收尾，干净利落。", PreferredAPC: 2600051},
	{Job: 0, GrowType: 3, Title: "帝血弑天", IsSupport: false, BuffCallout: "暴走嗜血全开，压血线冲了！", BossCallout: "血魔弑天已蓄力，领主直接秒！", ClearCallout: "痛快！今天深渊必出荒古！", PreferredAPC: 10015717},
	{Job: 0, GrowType: 4, Title: "天帝", IsSupport: false, BuffCallout: "杀意波动与挫折意志已激活！", BossCallout: "大冰大火接雷神降世，控死领主！", ClearCallout: "修罗邪光斩开路，稳得很。", PreferredAPC: 2600051},
	{Job: 0, GrowType: 5, Title: "夜刀神", IsSupport: false, BuffCallout: "双魂共鸣已开，鬼步连携就绪！", BossCallout: "冥灵断魂斩锁定领主弱点！", ClearCallout: "剑与怨魂合二为一，漂亮。", PreferredAPC: 10015717},
	{Job: 1, GrowType: 1, Title: "念帝", IsSupport: true, HealThreshold: 80, BuffCallout: "光之兵刃与风之气息已套，念气罩随时接应！", BossCallout: "念帝旋天破聚能，站罩子里全力输出！", HealCallout: "开念气罩保护队长，别慌！", ClearCallout: "光兵辅助到位，效率拉满。", PreferredAPC: 2600261},
	{Job: 1, GrowType: 2, Title: "极武圣", IsSupport: false, BuffCallout: "强拳霸体护甲已开，准备贴脸寸拳！", BossCallout: "武神强踢锁定领主，一脚定乾坤！", ClearCallout: "拳拳到肉，再来一管疲劳！", PreferredAPC: 2600045},
	{Job: 2, GrowType: 1, Title: "掠天之翼", IsSupport: false, BuffCallout: "死亡左轮满暴击，移动射击掩护！", BossCallout: "第七翼动清场，看我华丽乱射！", ClearCallout: "弹无虚发，深渊柱子快闪！", PreferredAPC: 10015720},
	{Job: 2, GrowType: 2, Title: "毁灭者", IsSupport: false, BuffCallout: "潜能爆发校准完毕，远程重火支援！", BossCallout: "卫星射线加毁灭射线，火力全开！", ClearCallout: "重火器洗地就是舒坦。", PreferredAPC: 10015720},
	{Job: 3, GrowType: 1, Title: "元素圣灵", IsSupport: false, BuffCallout: "元素点燃四灯全亮，魔法秀就绪！", BossCallout: "第六元素湮灭领主，注意走位！", ClearCallout: "四系元素共鸣，完美收工。", PreferredAPC: 2600260},
	{Job: 3, GrowType: 4, Title: "古灵精怪", IsSupport: true, HealThreshold: 75, BuffCallout: "远古魔法书与幸运棒棒糖已上！", BossCallout: "电塔先控住领主，乌洛波洛斯之环启动！", HealCallout: "细雪之舞给你回口血，稳住！", ClearCallout: "大成功！今天运气超棒~", PreferredAPC: 2600261},
	{Job: 4, GrowType: 1, Title: "神思者", IsSupport: true, HealThreshold: 85, BuffCallout: "荣誉祝福、武器祝福、天使祝福三祝福已满，二觉叠层启动！", BossCallout: "天启之珠太阳已升起，队长爆发全交！", HealCallout: "圣愈之风与生命源泉已给队长套上，死不了！", ClearCallout: "精奶护航，一路绿灯。", PreferredAPC: 2600261},
	{Job: 5, GrowType: 1, Title: "绯红玫瑰", IsSupport: false, BuffCallout: "死亡左轮与锁链截击准备就绪！", BossCallout: "血舞祭绝杀领主，别眨眼！", ClearCallout: "玫瑰绽放，下一图走起。", PreferredAPC: 10015721},
	{Job: 5, GrowType: 4, Title: "芙蕾雅", IsSupport: false, BuffCallout: "超负荷装填冰冻弹，空中火力掩护！", BossCallout: "决战之日空投轰炸，全屏清扫！", ClearCallout: "空中支援任务完成！", PreferredAPC: 10015721},
	{Job: 6, GrowType: 1, Title: "月影星劫", IsSupport: false, BuffCallout: "双剑精通攒星完毕，高速切入！", BossCallout: "月影突袭收割领主，连击拉满！", ClearCallout: "终结追击，干净利落。", PreferredAPC: 2600579},
	{Job: 7, GrowType: 2, Title: "极武皇", IsSupport: false, BuffCallout: "烈焰燃烧全开，瞬步贴身突进！", BossCallout: "霸皇断空拳正中靶心！", ClearCallout: "这波爆发够劲！", PreferredAPC: 10015717},
	{Job: 8, GrowType: 2, Title: "刹那永恒", IsSupport: false, BuffCallout: "寒冰之境减抗光环已开，不死之身待命！", BossCallout: "永罪冰狱冻结领主，全力集火！", ClearCallout: "冰晶碎裂，清爽过图。", PreferredAPC: 2600582},
	{Job: 11, GrowType: 1, Title: "剑皇", IsSupport: false, BuffCallout: "人剑合一满级换装完毕，帝国剑术待命！", BossCallout: "极·驭剑术时空斩，一剑破万法！", ClearCallout: "宗妹拔刀，寸草不生。", PreferredAPC: 10015719},
	{Job: 11, GrowType: 2, Title: "暗帝", IsSupport: true, HealThreshold: 70, BuffCallout: "暗影蓄能完毕，大师球随时强控！", BossCallout: "暗影囚杀接末日杀戮，领主别想动！", HealCallout: "暗影遁行吸引仇恨，队长先回状态！", ClearCallout: "控制链完美衔接。", PreferredAPC: 10015719},
	{Job: 11, GrowType: 3, Title: "剑豪", IsSupport: false, BuffCallout: "五气朝元叠满，双刀流准备进场！", BossCallout: "月华万象接樱花劫，全屏华丽斩击！", ClearCallout: "剑气如花，赏心悦目。", PreferredAPC: 10015719},
	{Job: 12, GrowType: 3, Title: "破晓女神", IsSupport: true, HealThreshold: 80, BuffCallout: "信仰之念全队30%技攻与暴击率已套满！", BossCallout: "神光庇护接破晓降临，聚怪回血一气呵成！", HealCallout: "圣盾减伤与神光回血已开，放心站撸！", ClearCallout: "帕拉丁拍地板，搬砖团本两开花。", PreferredAPC: 2600261},
	{Job: 13, GrowType: 1, Title: "圣武枪魂", IsSupport: false, BuffCallout: "无双枪术姿态就绪，蜃影连环突刺！", BossCallout: "极灭·横扫千军穿透领主！", ClearCallout: "长枪所向，无人能挡。", PreferredAPC: 10015717},
	{Job: 14, GrowType: 1, Title: "炽天使", IsSupport: true, HealThreshold: 85, BuffCallout: "勇气祝福与守护祝福已铺，勇气圣歌全程增幅！", BossCallout: "圣光天启与救赎彼岸圣枪齐开，队长全力爆发！", HealCallout: "治愈祈祷、新生圣歌、圣佑之阵连开，血线稳稳拉满！", ClearCallout: "炽天使圣歌护佑，闪光属于队长！", PreferredAPC: 2600261},
	{Job: 14, GrowType: 2, Title: "神龙天女", IsSupport: true, HealThreshold: 75, BuffCallout: "神谕之祈愿全队增伤已加，驱邪咒准备！", BossCallout: "现身吧神龙！龙怒天罚轰击领主！", HealCallout: "替身草人与祈福保护已就位！", ClearCallout: "神龙赐福，祝把把出史诗~", PreferredAPC: 2600261},
}

// botNostalgicNames are GB18030-safe (<= 14 GBK bytes) nostalgic DNF player names
// curated from 70S2A3 s2a3.sqlite (profanity/watermark entries strictly filtered out)
// blended with classic 90-cap Arad community nicknames.
var botNostalgicNames = []string{
	"独舞花火", "绝版烟雨", "断弦听风", "恋上狂少", "残风追云", "独舞尘缘", "星夜魅影", "少爷若梦",
	"心碎尘缘", "逆天夕颜", "魅影归来", "龙魂独醉", "醉过无悔", "荒野孤狼", "若梦随风", "星辰无悔",
	"流年小鱼", "夕颜天涯", "破晓晨曦", "飞雪独醉", "流年小雨", "梦回晨曦", "葬爱流星", "流星随风",
	"雪舞倾城", "传说冷月", "落叶流星", "枫叶知秋", "花火不哭", "情义小雨", "情义无痕", "寂寞紫轩",
	"剑舞红尘", "秋风落叶", "红眼不死", "白手起家", "修罗天道", "鬼影重重", "念气百花", "寸拳武神",
	"漫游枪神", "重炮毁灭", "元素星辰", "魔道棒糖", "神思圣骑", "炽天圣歌", "剑宗帝国", "暗帝幽影",
	"帕拉破晓", "剑影双魂", "魔界闪光", "卢克主C", "安徒恩奶", "深渊光头", "荒古太刀", "圣耀救赎",
	"超大陆魂", "恶魔猎手", "娜迦王冠", "七宗罪奶", "海伯伦光", "恍惚三神", "万世荣光", "时光轨迹",
	"铁马长戈", "星辰命运", "清泉流响", "氤氲之息", "启明星引", "英雄王证", "石碑铭文", "混沌耳环",
	"黄金杯主", "妖刀村正", "荒古巨剑", "圣耀十字", "苍木之冥", "神王十字", "星际毁灭", "灵魂剥离",
	"暗影蔽日", "地狱浩劫", "冰火清影", "月影霜岚", "云梦泽畔", "听雨轩主", "墨染青衫", "踏雪寻梅",
	"风华绝代", "剑指苍穹", "一剑霜寒", "醉卧沙场", "夜雨微澜", "浮生若梦", "半城烟沙", "青衫仗剑",
	"沧海月明", "烟雨江南", "北风吹雪", "南柯一梦", "长安故人", "洛阳布衣", "潇湘夜雨", "孤城落日",
	"星河滚烫", "晚风温柔", "清风明月", "山海皆平", "人间惊鸿", "白衣胜雪", "紫气东来", "凌云壮志",
	"逆水寒剑", "天涯明月", "塞北孤烟", "江南折柳", "剑气纵横", "刀光剑影", "枪出如龙", "圣光普照",
	"神圣咏叹", "勇气赞歌", "破极一闪", "拔刀斩月", "嗜血封魔", "不动明王", "念帝归心", "百花缭乱",
	"死亡左轮", "狂暴重炮", "机械战神", "冰结永恒", "古灵魔女", "绯红之舞", "芙蕾雅翼", "月影星劫",
	"剑皇天威", "剑豪樱劫", "破晓之盾", "无双枪魂", "夜刀鬼步", "阿拉德魂", "赫顿故人", "艾尔文风",
	"西海岸浪", "天帷浮云", "雪山冰峰", "暗黑城影", "根特枪声", "素喃武魂", "时空旅人", "发电站火",
	"寂静城光", "魔界旅者", "中央公园", "时间广场", "兽人峡谷", "恐怖栖息", "疾风地带", "红色魔女",
}

type botTownHubSpec struct {
	TownID        byte
	AreaID        byte
	Label         string
	BotCount      int
	HasDisjoint   bool
	DisjointLabel string
}

// bot90CNPrimaryHubs defines the real 90CN V221 PVF-verified town & dungeon-gate areas
// (strictly excluding boundary Gate_*.map and private new_seria_room.map).
var bot90CNPrimaryHubs = []botTownHubSpec{
	{TownID: 38, AreaID: 0, Label: "艾尔文防线", BotCount: 12, HasDisjoint: true, DisjointLabel: "艾尔文11级免费分解"},
	{TownID: 38, AreaID: 2, Label: "洛兰入口", BotCount: 8, HasDisjoint: true, DisjointLabel: "洛兰口11级免费分解"},
	{TownID: 39, AreaID: 0, Label: "赫顿玛尔大街", BotCount: 18, HasDisjoint: true, DisjointLabel: "赫顿11级免费分解"},
	{TownID: 39, AreaID: 1, Label: "赫顿市政广场", BotCount: 12, HasDisjoint: true, DisjointLabel: "广场11级免费分解"},
	{TownID: 39, AreaID: 2, Label: "赫顿玛尔后街", BotCount: 8, HasDisjoint: false},
	{TownID: 40, AreaID: 0, Label: "西海岸港口", BotCount: 10, HasDisjoint: true, DisjointLabel: "西海岸11级免费分解"},
	{TownID: 42, AreaID: 0, Label: "暗黑城广场", BotCount: 10, HasDisjoint: true, DisjointLabel: "暗黑城11级免费分解"},
	{TownID: 43, AreaID: 0, Label: "斯顿雪域", BotCount: 8, HasDisjoint: true, DisjointLabel: "雪山11级免费分解"},
	{TownID: 6, AreaID: 0, Label: "根特皇都", BotCount: 8, HasDisjoint: true, DisjointLabel: "根特11级免费分解"},
	{TownID: 11, AreaID: 0, Label: "虚祖素喃", BotCount: 8, HasDisjoint: true, DisjointLabel: "素喃11级免费分解"},
	{TownID: 14, AreaID: 0, Label: "斯曼工业基地", BotCount: 8, HasDisjoint: true, DisjointLabel: "发电站11级免费分解"},
	{TownID: 19, AreaID: 1, Label: "苍穹贵族号", BotCount: 10, HasDisjoint: true, DisjointLabel: "安徒恩11级免费分解"},
	{TownID: 22, AreaID: 1, Label: "克洛诺斯岛", BotCount: 10, HasDisjoint: true, DisjointLabel: "卢克岛11级免费分解"},
	{TownID: 30, AreaID: 1, Label: "魔界营地", BotCount: 10, HasDisjoint: true, DisjointLabel: "魔界营11级免费分解"},
	{TownID: 31, AreaID: 1, Label: "魔界中央公园", BotCount: 16, HasDisjoint: true, DisjointLabel: "魔界11级免费分解"},
	{TownID: 31, AreaID: 2, Label: "魔界裂缝入口", BotCount: 10, HasDisjoint: true, DisjointLabel: "裂缝口11级免费分解"},
}

type botMarketItemSpec struct {
	ItemID       uint32
	Name         string
	BasePrice    int64
	StackMin     int64
	StackMax     int64
	TargetStacks int
}

// bot90CNMarketCatalog lists 100% Script.pvf-verified 90CN tradable essentials.
var bot90CNMarketCatalog = []botMarketItemSpec{
	{ItemID: 3037, Name: "无色小晶块", BasePrice: 95, StackMin: 500, StackMax: 5000, TargetStacks: 6},
	{ItemID: 3035, Name: "红色小晶块", BasePrice: 480, StackMin: 200, StackMax: 2000, TargetStacks: 4},
	{ItemID: 3036, Name: "蓝色小晶块", BasePrice: 420, StackMin: 200, StackMax: 2000, TargetStacks: 4},
	{ItemID: 3034, Name: "白色小晶块", BasePrice: 420, StackMin: 200, StackMax: 2000, TargetStacks: 4},
	{ItemID: 3033, Name: "黑色小晶块", BasePrice: 420, StackMin: 200, StackMax: 2000, TargetStacks: 4},
	{ItemID: 3262, Name: "金色小晶块", BasePrice: 1650, StackMin: 100, StackMax: 1000, TargetStacks: 4},
	{ItemID: 3341, Name: "魔刹石", BasePrice: 3800, StackMin: 50, StackMax: 500, TargetStacks: 6},
	{ItemID: 10099829, Name: "数据芯片", BasePrice: 6500, StackMin: 30, StackMax: 300, TargetStacks: 5},
	{ItemID: 10161610, Name: "诞生之芽", BasePrice: 2900, StackMin: 50, StackMax: 500, TargetStacks: 6},
	{ItemID: 3242, Name: "矛盾的结晶体", BasePrice: 68000, StackMin: 10, StackMax: 100, TargetStacks: 5},
	{ItemID: 3245, Name: "浓缩的异界精髓", BasePrice: 145000, StackMin: 5, StackMax: 30, TargetStacks: 4},
	{ItemID: 3331, Name: "深渊派对挑战书", BasePrice: 18500, StackMin: 50, StackMax: 400, TargetStacks: 6},
	{ItemID: 3167, Name: "上级元素结晶", BasePrice: 1200, StackMin: 100, StackMax: 1000, TargetStacks: 4},
	{ItemID: 3166, Name: "下级元素结晶", BasePrice: 380, StackMin: 200, StackMax: 1500, TargetStacks: 3},
	{ItemID: 2610041, Name: "强韧的灵魂精髓", BasePrice: 12500, StackMin: 10, StackMax: 80, TargetStacks: 3},
	{ItemID: 2600021, Name: "精神刺激灵药", BasePrice: 24000, StackMin: 5, StackMax: 50, TargetStacks: 5},
	{ItemID: 2600656, Name: "斗神之吼秘药", BasePrice: 19500, StackMin: 10, StackMax: 80, TargetStacks: 5},
	{ItemID: 2600023, Name: "天堂的HP药剂", BasePrice: 8800, StackMin: 10, StackMax: 100, TargetStacks: 4},
	{ItemID: 10015717, Name: "召唤索德罗斯", BasePrice: 32000, StackMin: 5, StackMax: 30, TargetStacks: 4},
	{ItemID: 2600261, Name: "28号", BasePrice: 16000, StackMin: 5, StackMax: 40, TargetStacks: 4},
}

var botChatterRecruitment = []string{
	"时间广场深渊连刷，出闪光互相截图沾喜气！",
	"暴走安徒恩每日1=3，来个光兵或者炽天使奶妈直接开！",
	"卢克普通每日清票，有90B套熟练C，来个敬业奶就走！",
	"魔界裂缝清疲劳，有没有一起互带小号的兄弟？",
	"异界远古每日速通车，免费带萌新做换装，上车滴滴！",
	"超时空漩涡开荒练习队，来心态好的奶和25仔，不压力！",
	"格兰迪砖厂竞速交流，格蓝迪主C求加好友一起肝！",
	"悲叹之塔+绝望之塔每日打卡完事，去魔界刷两管深渊去~",
}

var botChatterBanter = []string{
	"凯丽我谢谢你啊，攒了一周的金币连碎两把12，心态微崩！",
	"刚才时间广场光头了一整管疲劳，最后一把握草真闪了恍惚之境！",
	"有没有懂哥说说，超大陆和恶魔猎手哪个在卢克手感更好？",
	"今天门口那台11级免费分解机真良心，刚分出一波无色暴击！",
	"许愿清泉流响！许愿启明星的指引！二等一卡我半个月了呜呜呜！",
	"刚把多出来的魔刹石和挑战书挂拍卖行，秒被商人大佬收走了，舒服！",
	"在赫顿玛尔听着老BGM站街看大家走来走去，一下回到当年通宵刷图的日子。",
	"奶妈勇气祝福刚堆到22级，有没有主C带我混个卢克摸金？",
	"克伦特也是个狠人，矛盾结晶体喂了一百多个还在原地踏步！",
	"兄弟们别忘了聊天打 /助战 领毕业人偶契约，单刷深渊带个28号和索爷巨丝滑！",
}

var botChatterFun = []string{
	"刚才刷图突然触发强敌乱入，打完居然给我爆了一把史诗和一堆挑战书！",
	"我家冒险团小号挂在主城溜达，刷完大号发现小号也跟着混了好多经验升级了~",
	"月光酒馆集合，今天不闪荒古太刀绝不下线！",
	"赫顿玛尔大街今天好热闹，满街都是天空套大佬。",
	"PK场练习模式练了一下午连招，感觉我白手里鬼接拔刀又精进了！",
	"刚吃了一瓶精神刺激灵药加斗神，伤害直接起飞！",
}

// 70S2A3 authentic quitting flash-sale ("退坑甩卖") speeches adapted to 90CN Auction flash rush.
var botScammerFarewellSpeeches = []string{
	"连续碎了三把荒古武器，凯丽你狠！退坑清仓，仓库材料1折刚挂拍卖行，大家自己抢！",
	"明天出远门出差好几个月，带不走这仓库，魔刹石挑战书斗神药全部骨折价挂拍卖了，手快有！",
	"孩子马上出生了，以后只能专心带娃，刚在拍卖行挂了一批白菜价深渊票和秘药，兄弟们珍重！",
	"强化最后一下没保住，心凉了，最后翻一页仓库1折挂拍卖行福利大家，抢完拉倒！",
	"准考证都打印了，这回真得收心闭关了！拍卖行刚上架一批退坑骨折材料，先抢先得！",
}

var botScammerCrowdReactions = []string{
	"卧槽真挂了！拍卖行搜到了，这价格跟白送一样！",
	"前排已经就位，手慢无，兄弟们冲拍卖行！",
	"抢到一组挑战书！感谢退坑老哥，祝老哥三次元一帆风顺！",
	"老板别停，还有矛盾和斗神药吗？数量唰唰往下掉！",
	"慢了一秒被你们秒光了？还有下一波吗老哥！",
	"抢到了抢到了！这波深渊票够刷三天时间广场了！",
}
