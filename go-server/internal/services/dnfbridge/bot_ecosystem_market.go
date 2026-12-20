package dnfbridge

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"

	dnfauction "longheng.io/server/internal/modules/dnf/auction"
	dnfrepo "longheng.io/server/internal/modules/dnf/repository"
)

// bot_ecosystem_market.go implements the Dual-Engine Smart Auction House:
//   - 70S2A3 fake_market automated supply + [auction_recycle] auto-buyout of
//     reasonably priced player listings with official mail gold settlement;
//   - 90JP npc_market dynamic supply-demand mean-reverting price drift;
//   - 70S2A3 [scammer_event] "quitting veteran 90%-off flash sale" megaphone &
//     crowd buying rush adapted natively to the 90CN Auction House.

func (rt *botEcosystemRuntime) isBotCharacterIDString(raw string) bool {
	val, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 16)
	if err != nil {
		return false
	}
	return uint16(val) >= botCharIDBase
}

func (rt *botEcosystemRuntime) baseReferencePrice(itemID uint32) int64 {
	for _, spec := range bot90CNMarketCatalog {
		if spec.ItemID == itemID {
			return spec.BasePrice
		}
	}
	if rt.service != nil {
		if pvfRef := rt.service.currentAuctionPVFReferencePrice(itemID); pvfRef > 0 {
			return max(500, int64(pvfRef)*2)
		}
	}
	return 5000
}

// currentMarketQuote returns the live 90JP-style mean-reverting dynamic quote for itemID.
func (rt *botEcosystemRuntime) currentMarketQuote(itemID uint32) int64 {
	base := rt.baseReferencePrice(itemID)
	rt.mu.Lock()
	bps := rt.marketPriceBps[itemID]
	rt.mu.Unlock()
	if bps <= 0 {
		bps = 10000
	}
	price := (base * bps) / 10000
	if price < 10 {
		price = 10
	}
	return price
}

func (rt *botEcosystemRuntime) nudgeMarketDemand(itemID uint32, deltaBps int64) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	cur := rt.marketPriceBps[itemID]
	if cur <= 0 {
		cur = 10000
	}
	next := cur + deltaBps
	if next < 7000 {
		next = 7000
	}
	if next > 13800 {
		next = 13800
	}
	rt.marketPriceBps[itemID] = next
}

func (rt *botEcosystemRuntime) meanRevertMarketQuotes() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for id, bps := range rt.marketPriceBps {
		if bps > 10050 {
			rt.marketPriceBps[id] = bps - 50
		} else if bps < 9950 {
			rt.marketPriceBps[id] = bps + 50
		} else {
			rt.marketPriceBps[id] = 10000
		}
	}
}

func (rt *botEcosystemRuntime) registerBotAuctionListingLocked(
	ctx context.Context,
	owner *dnfauction.Owner,
	repos dnfrepo.Group,
	merchant *botManagedActor,
	itemID uint32,
	count int64,
	unitPrice int64,
	duration time.Duration,
) (uint64, error) {
	if owner == nil || merchant == nil || count <= 0 || unitPrice <= 0 {
		return 0, dnfauction.ErrInvalidRequest
	}
	if !rt.service.currentAuctionItemEligible(itemID) {
		return 0, dnfauction.ErrInvalidRequest
	}
	sellerID := strconv.FormatUint(uint64(merchant.CharID), 10)
	now := rt.service.gameplayNow()

	// Top up merchant's temporary slot 0:90 and gold wallet before calling owner.Register.
	inv, found, err := repos.Inventory.Load(ctx, sellerID)
	if err != nil {
		return 0, err
	}
	if !found || inv.Slots == nil {
		inv = dnfrepo.InventoryRecord{
			CharacterID: sellerID,
			Slots:       make(map[string]dnfrepo.ItemStack),
		}
	}
	const stagingSlot int16 = 90
	inv.Slots[inventorySlotKey(0, stagingSlot)] = dnfrepo.ItemStack{
		ItemID: int64(itemID),
		Count:  count,
	}
	inv.UpdatedAt = now
	if err := repos.Inventory.Save(ctx, inv); err != nil {
		return 0, err
	}

	if ch, chFound, chErr := repos.Character.Load(ctx, sellerID); chErr == nil && chFound {
		if ch.Stats == nil {
			ch.Stats = make(map[string]int64)
		}
		if ch.Stats["gold"] < 500_000_000 {
			ch.Stats["gold"] = 1_800_000_000
			_ = dnfrepo.SaveCharacterFields(ctx, repos.Character, ch, dnfrepo.CharacterFieldStats)
		}
	}

	var listingID uint64
	var regErr error
	for attempt := 0; attempt < 4; attempt++ {
		listingID, regErr = owner.AllocateListingID(ctx)
		if regErr != nil {
			return 0, regErr
		}
		res, err := owner.Register(ctx, dnfauction.RegisterCommand{
			ListingID:    listingID,
			SellerID:     sellerID,
			AccountID:    merchant.AccountID,
			SellerName:   merchant.Name,
			ListType:     0,
			SourceSlot:   stagingSlot,
			ExpectedID:   int64(itemID),
			Count:        count,
			UnitPrice:    unitPrice,
			StartPrice:   -1,
			BuyoutPrice:  unitPrice,
			Deposit:      0,
			FeePercent:   dnfauction.DiscountedSaleFeePercent,
			Duration:     duration,
			ListingLimit: 250,
		})
		if err == nil {
			return res.Listing.ID, nil
		}
		regErr = err
		if err != dnfauction.ErrListingIDExists {
			break
		}
	}
	return 0, regErr
}

func (rt *botEcosystemRuntime) recycleCeilingForListing(listing dnfauction.Listing) int64 {
	itemID := uint32(listing.Item.ItemID)
	for _, spec := range bot90CNMarketCatalog {
		if spec.ItemID == itemID {
			// Accept any player listing up to 118% of live dynamic quote.
			return (rt.currentMarketQuote(itemID)*118 + 99) / 100
		}
	}
	// Non-cataloged tradables (e.g. player-dropped cards, beads, Pink/Legendary gear):
	// allow auto-recycle at reasonable nostalgia prices based on PVF reference price.
	pvfRef := int64(0)
	if rt.service != nil {
		pvfRef = int64(rt.service.currentAuctionPVFReferencePrice(itemID))
	}
	if listing.Item.Count == 1 && pvfRef >= 2000 {
		// Single equipment / rare card: recycle up to max(350,000, 6x PVF price), capped at 5,000,000.
		return min(5_000_000, max(350_000, pvfRef*6))
	}
	return min(250_000, max(15_000, pvfRef*3))
}

func (rt *botEcosystemRuntime) tickMarketSupplyAndRecycle() {
	s := rt.service
	if s == nil {
		return
	}
	rt.mu.Lock()
	merchants := append([]*botManagedActor(nil), rt.marketBots...)
	rt.mu.Unlock()
	if len(merchants) == 0 {
		return
	}

	repos, ok := s.repositoryGroup()
	if !ok || repos.Character == nil || repos.Inventory == nil {
		return
	}
	owner, err := s.currentAuctionOwner()
	if err != nil || owner == nil {
		return
	}

	ctx, cancel := context.WithTimeout(rt.ctx, 20*time.Second)
	defer cancel()

	rt.meanRevertMarketQuotes()

	s.auctionMu.Lock()
	defer s.auctionMu.Unlock()

	if err := owner.EnsureEscrow(ctx); err != nil {
		return
	}
	allListings, err := owner.Search(ctx, nil)
	if err != nil {
		return
	}

	botCountByItem := make(map[uint32]int)
	var playerCandidates []dnfauction.Listing
	for _, l := range allListings {
		itemID := uint32(l.Item.ItemID)
		if rt.isBotCharacterIDString(l.SellerID) {
			botCountByItem[itemID]++
			continue
		}
		if l.HasBuyout() && l.Item.Count > 0 && l.UnitPrice > 0 {
			playerCandidates = append(playerCandidates, l)
		}
	}

	// 1. Auto-Restock 90CN Auction Catalog (`70S2A3` fake_market + `90JP` dynamic pricing)
	restocked := 0
	for idx, spec := range bot90CNMarketCatalog {
		target := spec.TargetStacks
		if testing.Testing() && target > 2 {
			target = 2
		}
		have := botCountByItem[spec.ItemID]
		if have < target && have == 0 {
			// If players bought out earlier stacks, nudge dynamic price slightly up (+80 bps).
			rt.nudgeMarketDemand(spec.ItemID, 80)
		}
		for have < target && restocked < 32 {
			merchant := merchants[(idx+have+restocked)%len(merchants)]
			quote := rt.currentMarketQuote(spec.ItemID)
			// Apply -12% .. +15% natural merchant spread
			spreadPct := 88 + int64(rand.IntN(28))
			unitPrice := max(10, (quote*spreadPct)/100)
			qty := spec.StackMin
			if spec.StackMax > spec.StackMin {
				qty += int64(rand.IntN(int(spec.StackMax-spec.StackMin) + 1))
			}
			// Round stack size nicely for clean auction display
			if qty >= 100 {
				qty = (qty / 10) * 10
			}
			if _, regErr := rt.registerBotAuctionListingLocked(ctx, owner, repos, merchant, spec.ItemID, qty, unitPrice, 18*time.Hour); regErr != nil {
				break
			}
			have++
			restocked++
		}
	}

	// 2. Auto-Buyout Reasonable Player Listings (`70S2A3` [auction_recycle])
	recycled := 0
	for i, l := range playerCandidates {
		if recycled >= 12 {
			break
		}
		ceiling := rt.recycleCeilingForListing(l)
		if l.UnitPrice > ceiling {
			continue
		}
		total := l.BuyoutTotal()
		if total <= 0 || total > 500_000_000 {
			continue
		}
		buyer := merchants[i%len(merchants)]
		buyerID := strconv.FormatUint(uint64(buyer.CharID), 10)
		if buyerID == l.SellerID {
			continue
		}
		if ch, chFound, chErr := repos.Character.Load(ctx, buyerID); chErr == nil && chFound {
			if ch.Stats == nil {
				ch.Stats = make(map[string]int64)
			}
			if ch.Stats["gold"] < total+50_000_000 {
				ch.Stats["gold"] = max(1_800_000_000, total+200_000_000)
				_ = dnfrepo.SaveCharacterFields(ctx, repos.Character, ch, dnfrepo.CharacterFieldStats)
			}
		}
		_, buyErr := owner.Buy(ctx, dnfauction.BuyCommand{
			BuyerID:        buyerID,
			AccountID:      buyer.AccountID,
			ListingID:      l.ID,
			ExpectedItemID: l.Item.ItemID,
			Count:          l.Item.Count,
			Money:          total,
			WholeListing:   true,
		})
		if buyErr != nil {
			continue
		}
		recycled++
		// Settle seller's gold mail + online op169 sold banner immediately!
		_ = s.deliverCurrentAuctionPendingPayoutsLocked(ctx, owner, l.SellerID)
		// Drain buyer bot's pending delivery rows so escrow doesn't accumulate bot deliveries
		if deliveries, dErr := owner.PendingDeliveries(ctx, buyerID); dErr == nil {
			for _, d := range deliveries {
				_ = owner.ConfirmDeliveryMail(ctx, dnfauction.ConfirmDeliveryCommand{
					DeliveryID: d.ID,
					BuyerID:    buyerID,
				})
			}
		}
		s.notifyCurrentAuctionNoticeID(l.SellerID, currentAuctionNoticeRouteItem, currentAuctionNoticeKindSellerSold, l.Item.ItemID)
		// Player supply nudges dynamic price slightly down (-60 bps) per 90JP npc_market.
		rt.nudgeMarketDemand(uint32(l.Item.ItemID), -60)
		s.logInfo("dnfbridge bot auction recycle bought player listing",
			"listing_id", l.ID,
			"seller_id", l.SellerID,
			"buyer_bot", buyer.Name,
			"item_id", l.Item.ItemID,
			"count", l.Item.Count,
			"unit_price", l.UnitPrice,
			"total_gold", total)
	}
}

// triggerQuittingFlashSaleEvent reproduces 70S2A3's beloved [scammer_event] ("退坑甩卖抢购"):
// a quitting veteran shouts on World Megaphone, posts 90%-off high-demand 90CN items on
// the Auction House with a 25-second head-start for real players, while town bots cheer
// and compete for any leftover stacks after the head-start window!
func (rt *botEcosystemRuntime) triggerQuittingFlashSaleEvent() int {
	s := rt.service
	if s == nil {
		return 0
	}
	rt.mu.Lock()
	if len(rt.marketBots) < 2 {
		rt.mu.Unlock()
		return 0
	}
	rt.scammerRound++
	round := rt.scammerRound
	seller := rt.marketBots[(round+5)%len(rt.marketBots)]
	rival := rt.marketBots[(round+1)%len(rt.marketBots)]
	rt.mu.Unlock()

	repos, ok := s.repositoryGroup()
	if !ok || repos.Character == nil || repos.Inventory == nil {
		return 0
	}
	owner, err := s.currentAuctionOwner()
	if err != nil || owner == nil {
		return 0
	}

	flashPool := []struct {
		itemID uint32
		name   string
		count  int64
		price  int64
	}{
		{3331, "深渊派对挑战书", 80, 1800},
		{3341, "魔刹石", 120, 380},
		{3242, "矛盾的结晶体", 20, 6800},
		{2600656, "斗神之吼秘药", 25, 1900},
		{10099829, "数据芯片", 60, 650},
	}

	ctx, cancel := context.WithTimeout(rt.ctx, 12*time.Second)
	var postedIDs []uint64
	var postedItems []int64
	var postedNames []string
	s.auctionMu.Lock()
	if owner.EnsureEscrow(ctx) == nil {
		for i := 0; i < 3; i++ {
			pick := flashPool[(round+i)%len(flashPool)]
			lid, regErr := rt.registerBotAuctionListingLocked(ctx, owner, repos, seller, pick.itemID, pick.count, pick.price, 30*time.Minute)
			if regErr == nil && lid != 0 {
				postedIDs = append(postedIDs, lid)
				postedItems = append(postedItems, int64(pick.itemID))
				postedNames = append(postedNames, fmt.Sprintf("%s×%d(%d金)", pick.name, pick.count, pick.price))
			}
		}
	}
	s.auctionMu.Unlock()
	cancel()

	if len(postedIDs) == 0 {
		return 0
	}

	speech := botScammerFarewellSpeeches[round%len(botScammerFarewellSpeeches)]
	megaphoneText := fmt.Sprintf("%s 【本轮上架：%s】", speech, strings.Join(postedNames, "、"))
	rt.broadcastBotMegaphone(seller.Name, megaphoneText)

	// Schedule crowd reactions and 25s rival buyout cleanup so real players get first dibs!
	rt.wg.Add(1)
	go func(ids []uint64, itemIDs []int64, rivalBot *botManagedActor) {
		defer rt.wg.Done()
		defer recoverBotGoroutine(s, "market-crowd-buyout")
		select {
		case <-rt.ctx.Done():
			return
		case <-time.After(3 * time.Second):
			rt.broadcastRandomAreaCrowdReaction()
		}
		select {
		case <-rt.ctx.Done():
			return
		case <-time.After(25 * time.Second):
		}
		cctx, ccancel := context.WithTimeout(rt.ctx, 10*time.Second)
		defer ccancel()
		s.auctionMu.Lock()
		defer s.auctionMu.Unlock()
		rivalID := strconv.FormatUint(uint64(rivalBot.CharID), 10)
		for idx, lid := range ids {
			listing, lErr := owner.LoadListing(cctx, lid)
			if lErr != nil || listing.SellerID == rivalID {
				continue
			}
			_, bErr := owner.Buy(cctx, dnfauction.BuyCommand{
				BuyerID:        rivalID,
				AccountID:      rivalBot.AccountID,
				ListingID:      lid,
				ExpectedItemID: itemIDs[idx],
				Count:          listing.Item.Count,
				Money:          listing.BuyoutTotal(),
				WholeListing:   true,
			})
			if bErr == nil {
				if deliveries, dErr := owner.PendingDeliveries(cctx, rivalID); dErr == nil {
					for _, d := range deliveries {
						_ = owner.ConfirmDeliveryMail(cctx, dnfauction.ConfirmDeliveryCommand{DeliveryID: d.ID, BuyerID: rivalID})
					}
				}
			}
		}
	}(postedIDs, postedItems, rival)

	return len(postedIDs)
}
