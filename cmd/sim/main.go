// Command sim drives a running server over HTTP: moving riders, a stream of orders,
// the whole lifecycle. It fails (exit 1) on double assignment or a rider over capacity.
//
//	EVAL_ENABLED=true go run ./cmd/server &
//	go run ./cmd/sim -riders 100 -orders 300 -duration 2m
package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type actor struct {
	ID       string `json:"id"`
	Token    string `json:"token"`
	Capacity int    `json:"capacity"`
}

type sim struct {
	base, secret string
	hc           *http.Client
	lat, lng     float64

	throttled atomic.Int64 // 429 responses seen (clients retry them)

	mu        sync.Mutex
	acceptors map[string][]string // order id -> riders whose accept returned 200
	maxHeld   map[string]int      // rider id -> most orders held at once
	delivered int
	latencies []time.Duration // READY -> accepted
	readyAt   map[string]time.Time
}

func main() {
	base := flag.String("base", "http://localhost:8080", "server base URL")
	riders := flag.Int("riders", 100, "moving riders")
	orders := flag.Int("orders", 200, "orders to place")
	dur := flag.Duration("duration", 2*time.Minute, "window the orders are spread over")
	secret := flag.String("secret", "whsec_aiopen_r2_test", "webhook secret")
	lat := flag.Float64("lat", 12.97, "city centre latitude")
	lng := flag.Float64("lng", 77.59, "city centre longitude")
	flag.Parse()

	s := &sim{base: strings.TrimRight(*base, "/"), secret: *secret, hc: &http.Client{Timeout: 15 * time.Second},
		lat: *lat, lng: *lng, acceptors: map[string][]string{}, maxHeld: map[string]int{}, readyAt: map[string]time.Time{}}
	if err := s.run(*riders, *orders, *dur); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

func (s *sim) run(nRiders, nOrders int, dur time.Duration) error {
	var res struct {
		Riders      []actor `json:"riders"`
		Restaurants []actor `json:"restaurants"`
		Customers   []actor `json:"customers"`
	}
	body := map[string]any{"riders": nRiders, "restaurants": 10, "customers": 20, "rider_capacity": 2,
		"near": map[string]float64{"lat": s.lat, "lng": s.lng}}
	if code, err := s.do("POST", "/api/eval/actors", "", nil, body, &res); err != nil || code != 200 && code != 201 {
		return fmt.Errorf("eval actors: status %d err %v (is EVAL_ENABLED=true?)", code, err)
	}

	stop := make(chan struct{})
	var riderWG, orderWG sync.WaitGroup
	for _, r := range res.Riders {
		riderWG.Add(1)
		go func() { defer riderWG.Done(); s.rider(r, stop) }()
	}

	gap := dur / time.Duration(nOrders)
	for i := 0; i < nOrders; i++ {
		orderWG.Add(1)
		c, rest := res.Customers[i%len(res.Customers)], res.Restaurants[i%len(res.Restaurants)]
		go func() { defer orderWG.Done(); s.order(c, rest) }()
		time.Sleep(gap)
	}
	orderWG.Wait()

	// Let riders finish what they hold, then stop them.
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		done := s.delivered >= nOrders
		s.mu.Unlock()
		if done {
			break
		}
		time.Sleep(time.Second)
	}
	close(stop)
	riderWG.Wait()
	return s.report(nOrders, res.Riders)
}

// order places one order, pays it, and walks it to READY.
func (s *sim) order(c, rest actor) {
	var o struct {
		ID string `json:"id"`
	}
	req := map[string]any{"restaurant_id": rest.ID, "total": "250.00",
		"delivery": map[string]float64{"lat": s.lat + (rand.Float64()-0.5)*0.06, "lng": s.lng + (rand.Float64()-0.5)*0.06}}
	h := map[string]string{"Idempotency-Key": fmt.Sprintf("sim-%d-%d", time.Now().UnixNano(), rand.Int64())}
	if code, err := s.do("POST", "/api/orders", c.Token, h, req, &o); err != nil || code != 201 && code != 200 || o.ID == "" {
		fmt.Fprintf(os.Stderr, "create order: status %d err %v\n", code, err)
		return
	}
	s.webhook(o.ID, "250.00")
	s.status(rest.Token, o.ID, "ACCEPTED")
	time.Sleep(time.Duration(1+rand.IntN(3)) * time.Second) // prep time
	s.mu.Lock()
	s.readyAt[o.ID] = time.Now()
	s.mu.Unlock()
	s.status(rest.Token, o.ID, "READY")
}

func (s *sim) webhook(orderID, amount string) {
	raw := fmt.Sprintf(`{"id":"evt_%d","type":"payment.succeeded","data":{"order_id":%q,"amount":%s}}`, rand.Int64(), orderID, amount)
	t := fmt.Sprint(time.Now().Unix())
	m := hmac.New(sha256.New, []byte(s.secret))
	m.Write([]byte(t + "." + raw))
	h := map[string]string{"X-Signature": "t=" + t + ",v1=" + hex.EncodeToString(m.Sum(nil)), "Content-Type": "application/json"}
	s.raw("POST", "/api/payments/webhook", "", h, []byte(raw), nil)
}

func (s *sim) status(token, orderID, to string) int {
	code, _ := s.do("POST", "/api/orders/"+orderID+"/status", token, nil, map[string]string{"status": to}, nil)
	return code
}

// rider pings, polls offers, accepts, then carries each order to DELIVERED.
func (s *sim) rider(r actor, stop <-chan struct{}) {
	lat, lng := s.lat+(rand.Float64()-0.5)*0.06, s.lng+(rand.Float64()-0.5)*0.06
	var held atomic.Int32
	var carry sync.WaitGroup
	defer carry.Wait()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for n := 0; ; n++ {
		select {
		case <-stop:
			return
		case <-tick.C:
		}
		if n%3 == 0 { // ping about every 3 s while moving
			lat += (rand.Float64() - 0.5) * 0.002
			lng += (rand.Float64() - 0.5) * 0.002
			s.do("POST", "/api/riders/"+r.ID+"/location", r.Token, nil, map[string]float64{"lat": lat, "lng": lng}, nil)
		}
		var list struct {
			Offers []struct {
				OfferID string `json:"offer_id"`
				OrderID string `json:"order_id"`
			} `json:"offers"`
		}
		if code, _ := s.do("GET", "/api/riders/"+r.ID+"/offers", r.Token, nil, nil, &list); code != 200 {
			continue
		}
		for _, off := range list.Offers {
			code, _ := s.do("POST", "/api/riders/"+r.ID+"/offers/"+off.OfferID+"/accept", r.Token, nil, nil, nil)
			if code != 200 {
				continue // lost, expired, or no capacity: all legitimate
			}
			s.mu.Lock()
			s.acceptors[off.OrderID] = append(s.acceptors[off.OrderID], r.ID)
			if t, ok := s.readyAt[off.OrderID]; ok {
				s.latencies = append(s.latencies, time.Since(t))
			}
			s.mu.Unlock()
			if cur := int(held.Add(1)); cur > 0 {
				s.mu.Lock()
				if cur > s.maxHeld[r.ID] {
					s.maxHeld[r.ID] = cur
				}
				s.mu.Unlock()
			}
			carry.Add(1)
			go func(orderID string) {
				defer carry.Done()
				time.Sleep(time.Duration(2+rand.IntN(4)) * time.Second)
				s.status(r.Token, orderID, "PICKED_UP")
				time.Sleep(time.Duration(2+rand.IntN(4)) * time.Second)
				if s.status(r.Token, orderID, "DELIVERED") == 200 {
					s.mu.Lock()
					s.delivered++
					s.mu.Unlock()
				}
				held.Add(-1)
			}(off.OrderID)
		}
	}
}

func (s *sim) report(nOrders int, riders []actor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var dup, over int
	for id, who := range s.acceptors {
		if len(who) > 1 {
			dup++
			fmt.Printf("DOUBLE ASSIGNMENT order=%s riders=%v\n", id, who)
		}
	}
	for _, r := range riders {
		if s.maxHeld[r.ID] > r.Capacity {
			over++
			fmt.Printf("OVER CAPACITY rider=%s held=%d cap=%d\n", r.ID, s.maxHeld[r.ID], r.Capacity)
		}
	}
	sort.Slice(s.latencies, func(i, j int) bool { return s.latencies[i] < s.latencies[j] })
	pct := func(p float64) time.Duration {
		if len(s.latencies) == 0 {
			return 0
		}
		return s.latencies[int(float64(len(s.latencies)-1)*p)]
	}
	fmt.Printf("orders=%d assigned=%d delivered=%d double=%d over_capacity=%d throttled(429)=%d\n",
		nOrders, len(s.acceptors), s.delivered, dup, over, s.throttled.Load())
	fmt.Printf("ready->accepted p50=%s p95=%s max=%s\n", pct(.5).Round(time.Millisecond), pct(.95).Round(time.Millisecond), pct(1).Round(time.Millisecond))
	if dup > 0 || over > 0 {
		return fmt.Errorf("%d double assignments, %d riders over capacity", dup, over)
	}
	return nil
}

func (s *sim) do(method, path, token string, hdr map[string]string, in, out any) (int, error) {
	var raw []byte
	if in != nil {
		raw, _ = json.Marshal(in)
		if hdr == nil {
			hdr = map[string]string{}
		}
		hdr["Content-Type"] = "application/json"
	}
	return s.raw(method, path, token, hdr, raw, out)
}

// raw sends one request; a 429 is counted and retried after Retry-After (default 1 s).
func (s *sim) raw(method, path, token string, hdr map[string]string, raw []byte, out any) (int, error) {
	for try := 0; try < 5; try++ {
		req, err := http.NewRequest(method, s.base+path, bytes.NewReader(raw))
		if err != nil {
			return 0, err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := s.hc.Do(req)
		if err != nil {
			return 0, err
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			s.throttled.Add(1)
			time.Sleep(time.Second)
			continue
		}
		if out != nil && resp.StatusCode < 300 {
			json.Unmarshal(b, out)
		}
		return resp.StatusCode, nil
	}
	return http.StatusTooManyRequests, nil
}
