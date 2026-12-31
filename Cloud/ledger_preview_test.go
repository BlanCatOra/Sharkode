// Opt-in, loopback-only visual review. This file is never linked into the gateway.
package main

import (
	"fmt"
	bolt "go.etcd.io/bbolt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalLedgerPreview(t *testing.T) {
	if os.Getenv("SHARKODE_LEDGER_PREVIEW") != "1" {
		t.Skip("local visual review only")
	}
	dir := t.TempDir()
	b, e := openBusiness(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer b.db.Close()
	g := gateway{dir: dir, biz: b}
	today := time.Now().UTC().Add(8 * time.Hour)
	g.fx.Store(&referenceRates{today.Format(time.DateOnly), map[string]float64{"CNY": 7.8, "USD": 1.1, "EUR": 1}})
	day := func(i int) string { return today.AddDate(0, 0, i).Format("2006-01-02") }
	if err := b.db.Update(func(tx *bolt.Tx) error {
		for i := 0; i < 37; i++ {
			name := fmt.Sprintf("studio-%03d", i+1)
			if err := os.WriteFile(filepath.Join(dir, "user-"+name), []byte("{}"), 0600); err != nil {
				return err
			}
			if err := indexActive(tx, name+"/day/"+day(-i%7)); err != nil {
				return err
			}
			if i%4 != 0 {
				if err := indexActive(tx, name+"/day/"+day(-8)); err != nil {
					return err
				}
			}
			if i%3 == 0 {
				if err := save(tx, "accounts", name, customer{GrantUntil: today.AddDate(0, 1, 0).Unix()}); err != nil {
					return err
				}
			}
		}
		for i := 0; i < 36; i++ {
			price := []int64{9800, 26800, 88800}[i%3]
			at := time.Now().Add(-time.Duration(i*9) * time.Hour)
			item := sale{SKU: []string{memberSKU, quarterlySKU, yearlySKU}[i%3], Owner: fmt.Sprintf("studio-%03d", i+1), Purchased: at.UnixMilli(), Signed: at.UnixMilli(), Until: at.AddDate(0, []int{1, 3, 12}[i%3], 0).Unix(), Price: &price, Currency: "CNY"}
			if i%7 == 1 {
				item.Currency = "USD"
				price = 4990
			}
			if i%9 == 2 {
				item.Owner = "apple-000000000000000000000000000000"
			}
			if i%5 == 3 {
				price = 0
			}
			if i%10 == 4 {
				item.Price = nil
			}
			if i%12 == 5 {
				item.Revoked = true
			}
			if i%8 == 6 {
				item.Offer = 3
				price = 0
			}
			if err := save(tx, "transactions", fmt.Sprint(100000000000000+i), item); err != nil {
				return err
			}
		}
		for i := -13; i <= 0; i++ {
			n := (i + 14) % 7
			for j := 0; j < 12; j++ {
				direct := 10 + (n+j)%9
				for key, count := range map[string]int{"start": 21, "directFirst": direct, "relayFirst": 20 - direct, "promoted": 1, "first": direct - 1, "outTimeout": 1} {
					for _, path := range []string{"exp/ios.304.macos.304.wifi.auto.cold.open/", fmt.Sprintf("open15/%02d:%02d/", 9+j/4, j%4*15)} {
						if err := bump(tx, "/transport/"+day(i)+"/"+path+key, count); err != nil {
							return err
						}
					}
				}
			}
			for key, count := range map[string]int{"viewers": 100, "everDirect": 90 + n, "attempt": 10000, "direct": []int{9912, 9929, 9925, 9936, 9942, 9936, 9942}[n], "ws": []int{198, 207, 186, 183, 175, 165, 132}[n] * 10000000, "rpc": 50000} {
				if err := bump(tx, "/transport/"+day(i)+"/"+key, count); err != nil {
					return err
				}
			}
		}
		for i := 1; i <= 2; i++ {
			id := fmt.Sprintf("%016x", i)
			if err := save(tx, "support", id, supportTicket{ID: id, Email: fmt.Sprintf("studio%d@example.invalid", i), At: time.Now().Add(-time.Duration(i*3) * time.Hour).Unix(), Message: []string{"", "希望更新设备备注", "订阅恢复后如何查看有效期？"}[i]}); err != nil {
				return err
			}
		}
		for _, a := range [][3]string{{"运营", "更新账户权益", "studio-003"}, {"客服", "关闭支持请求", "工单 014"}, {"负责人", "更新登录方式", "邮箱登录"}} {
			if err := writeAudit(tx, a[0], a[1], a[2]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	admin := g.adminHandler()
	files := http.FileServer(http.Dir("../Web"))
	ln, err := net.Listen("tcp", "127.0.0.1:48962")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != ln.Addr().String() || r.Method != "GET" {
			http.Error(w, "本地预览为只读", 403)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/manage/", 302)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/manage/") {
			r.URL.Path = strings.TrimPrefix(r.URL.Path, "/manage")
			admin.ServeHTTP(w, withOperator(r, operator{Name: "Sharkode", Role: "owner"}))
			return
		}
		if (strings.HasPrefix(r.URL.Path, "/console-kit/") || strings.HasPrefix(r.URL.Path, "/media/") || r.URL.Path == "/admin-style.css") && !strings.HasSuffix(r.URL.Path, "/") {
			files.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	})
	srv := http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second}
	t.Log("只读测试工作台 http://" + ln.Addr().String() + "/manage/")
	t.Fatal(srv.Serve(ln))
}
