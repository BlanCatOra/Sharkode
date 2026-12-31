package main

import (
	bolt "go.etcd.io/bbolt"
	"sort"
	"time"
)

// Business dates are calendar days in Beijing, represented at UTC midnight
// like overview(). Values in money maps are thousandths of the original unit.
type ratio struct{ Hits, Eligible int }
type remoteCohort struct{ D1, D7, D30 ratio }
type growthDay struct {
	DailyPayers                                                                 int
	CNYCents                                                                    *int64
	RateDate, RateSource                                                        string
	missingCurrency                                                             bool
	Remote                                                                      remoteCohort
	Date                                                                        string
	Registered, Invited, Activated, InvitedPaid, PaidOrders, Renewals, Lifetime int
	D1, D7, D30, Pay7, Renew7                                                   ratio
	Gross                                                                       map[string]int64
}
type growthReport struct {
	Schema                                                                              int
	Generated                                                                           time.Time
	Accounts, UncertainRegistration, Payers, PeriodPayers, Undated, ActiveSubscriptions int
	MRR                                                                                 map[string]float64
	Days                                                                                []growthDay
}

func bizDate(t time.Time) time.Time { return t.UTC().Add(8 * time.Hour).Truncate(24 * time.Hour) }
func (g *gateway) growth(span int, end, now time.Time) (growthReport, error) {
	names, err := g.accountNames()
	r := growthReport{Schema: 1, Generated: now, Accounts: len(names), MRR: map[string]float64{}}
	if err != nil {
		return r, err
	}
	start := end.AddDate(0, 0, 1-span)
	today := bizDate(now)
	for i := 0; i < span; i++ {
		r.Days = append(r.Days, growthDay{Date: start.AddDate(0, 0, i).Format(time.DateOnly), Gross: map[string]int64{}})
	}
	day := func(d time.Time) *growthDay {
		if d.Before(start) || d.After(end) {
			return nil
		}
		return &r.Days[int(d.Sub(start).Hours()/24)]
	}
	registered := map[string]time.Time{}
	for _, u := range names {
		stamp, estimated := registration(g.dir, u)
		if stamp <= 0 || estimated {
			r.UncertainRegistration++
			continue
		}
		registered[u] = time.Unix(stamp, 0)
	}
	err = g.biz.db.View(func(t *bolt.Tx) error {
		paid := map[string][]consoleRecord{}
		period := map[string]bool{}
		dailyPayers := map[[2]string]bool{}
		undated := map[string]bool{}
		collect := func(x consoleRecord) {
			if x.State != "valid" || x.Source == "gift" || x.Reason == "ENTITLEMENT" || x.Price == nil || *x.Price <= 0 || x.User == "" || x.User == "待关联账号" {
				return
			}
			at := x.At
			if x.Source == "android" {
				at = x.SignedAt
			}
			if at == nil {
				r.Undated++
				undated[x.User] = true
				return
			}
			x.At = at
			paid[x.User] = append(paid[x.User], x)
			if row := day(bizDate(*at)); row != nil {
				period[x.User] = true
				k := [2]string{row.Date, x.User}
				if !dailyPayers[k] {
					row.DailyPayers++
					dailyPayers[k] = true
				}
				row.PaidOrders++
				if x.Currency != "" {
					row.Gross[x.Currency] += *x.Price
				} else {
					row.missingCurrency = true
				}
				if x.Reason == "RENEWAL" {
					row.Renewals++
				}
				if lifetimeProduct(x.Description) {
					row.Lifetime++
				}
			}
		}
		if e := bucket(t, "transactions").ForEach(func(k, v []byte) error {
			x, e := consoleRecordFor("transactions", k, v)
			if e == nil {
				collect(x)
			}
			return e
		}); e != nil {
			return e
		}
		if e := androidRecords(t, collect); e != nil {
			return e
		}
		r.Payers = len(paid)
		r.PeriodPayers = len(period)
		for _, list := range paid {
			sort.Slice(list, func(i, j int) bool { return list[i].At.Before(*list[j].At) })
			var active *consoleRecord
			for i, x := range list {
				if x.Source != "store" || !subscriptionSKU(x.Description) || x.Until <= 0 {
					continue
				}
				if x.Until > now.Unix() && !x.At.After(now) {
					active = &list[i]
				}
				due := time.Unix(x.Until, 0)
				row := day(bizDate(due))
				if row == nil || due.Add(7*24*time.Hour).After(now) {
					continue
				}
				// Study only the immediately following paid Apple subscription;
				// an intervening purchase or upgrade isn't evidence of renewal.
				row.Renew7.Eligible++
				for _, next := range list[i+1:] {
					if next.Source != "store" || !subscriptionSKU(next.Description) {
						continue
					}
					if next.Reason == "RENEWAL" && !next.At.Before(due.Add(-24*time.Hour)) && !next.At.After(due.Add(7*24*time.Hour)) && next.Until > x.Until {
						row.Renew7.Hits++
					}
					break
				}
			}
			if active != nil && active.Currency != "" {
				months := map[string]float64{memberSKU: 1, quarterlySKU: 3, yearlySKU: 12}
				r.MRR[active.Currency] += float64(*active.Price) / months[active.Description]
				r.ActiveSubscriptions++
			}
		}
		for u, stamp := range registered {
			d := bizDate(stamp)
			row := day(d)
			if row == nil {
				continue
			}
			row.Registered++
			for n, rate := range map[int]*ratio{1: &row.D1, 7: &row.D7, 30: &row.D30} {
				target := d.AddDate(0, 0, n)
				if target.Before(today) {
					rate.Eligible++
					key := target.Format(time.DateOnly)
					if activeBetween(t, u, key, key) {
						rate.Hits++
					}
				}
			}
			if !d.AddDate(0, 0, 7).After(today) && !undated[u] {
				row.Pay7.Eligible++
				if list := paid[u]; len(list) > 0 && !list[0].At.Before(stamp) && bizDate(*list[0].At).Before(d.AddDate(0, 0, 7)) {
					row.Pay7.Hits++
				}
			}
		}
		for i := range r.Days {
			row := &r.Days[i]
			if e := load(t, "settings", "remote.v1/"+row.Date, &row.Remote); e != nil {
				return e
			}
		}
		return walkFriends(t, "in/", func(x friendInvite) error {
			if row := day(bizDate(time.Unix(x.At, 0))); row != nil {
				row.Invited++
				if x.Granted > 0 {
					row.Activated++
				}
				for _, order := range paid[x.To] {
					if order.At.Unix() >= x.At {
						row.InvitedPaid++
						break
					}
				}
			}
			return nil
		})
	})
	primary, backup := g.fx.Load(), g.fxBackup.Load()
	for i := range r.Days {
		d := &r.Days[i]
		if d.PaidOrders == 0 {
			d.CNYCents = new(int64)
			continue
		}
		a := transactionSummary{Amounts: d.Gross, Positive: d.PaidOrders, MissingCurrency: d.missingCurrency}
		a.convertAvailable(primary, backup, now)
		d.CNYCents, d.RateDate, d.RateSource = a.CNYCents, a.RateDate, a.RateSource
	}
	return r, err
}

// Once per Beijing day, freeze the previous day's rolling report. Keep the
// vintage separate from live reconstructions (refunds, deletion and late data).
func (g *gateway) archiveGrowth(now time.Time) error {
	end := bizDate(now).AddDate(0, 0, -1)
	key := "growth.v1/" + end.Format(time.DateOnly)
	var done bool
	if err := g.biz.db.View(func(t *bolt.Tx) error { done = bucket(t, "settings").Get([]byte(key)) != nil; return nil }); err != nil || done {
		return err
	}
	// Wait for the last minute of the prior day to settle.
	if now.UTC().Add(8*time.Hour).Hour() == 0 && now.Minute() < 3 {
		return nil
	}
	names, err := g.accountNames()
	if err != nil {
		return err
	}
	var cohorts remoteCohort
	date := end.Format(time.DateOnly)
	var started string
	if err = g.biz.db.View(func(t *bolt.Tx) error { return load(t, "settings", "remote.since", &started) }); err != nil {
		return err
	}
	if started != "" && started < date {
		for _, u := range names {
			stamp, estimated := registration(g.dir, u)
			if stamp <= 0 || estimated {
				continue
			}
			var rate *ratio
			switch int(end.Sub(bizDate(time.Unix(stamp, 0))).Hours() / 24) {
			case 1:
				rate = &cohorts.D1
			case 7:
				rate = &cohorts.D7
			case 30:
				rate = &cohorts.D30
			default:
				continue
			}
			rate.Eligible++
			var flag dailyProbe
			if err = g.biz.db.View(func(t *bolt.Tx) error { return load(t, "counts", g.probeKey(date, u), &flag) }); err != nil {
				return err
			}
			if flag.Seen {
				rate.Hits++
			}
		}
	}
	report, err := g.growth(31, end, now)
	if err != nil {
		return err
	}
	return g.biz.db.Update(func(t *bolt.Tx) error {
		if bucket(t, "settings").Get([]byte(key)) != nil {
			return nil
		}
		if started == "" {
			if e := save(t, "settings", "remote.since", bizDate(now).Format(time.DateOnly)); e != nil {
				return e
			}
		}
		if e := save(t, "settings", "remote.v1/"+date, cohorts); e != nil {
			return e
		}
		report.Days[len(report.Days)-1].Remote = cohorts
		return save(t, "settings", key, report)
	})
}
