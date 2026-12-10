// Command load is a simple load generator: N notes × E editors each, every
// editor sends an (opaque) update every interval and we measure ack latency.
//
//	go run ./test/load -base http://localhost:8080 -notes 20 -editors 10 -dur 30s
//
// The server must run with AUTH_RATE_PER_MIN high enough for the registrations,
// and send mail to Mailpit (as docker-compose does): accounts are activated
// through the emailed link, read from Mailpit's API.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

func main() {
	base := flag.String("base", "http://localhost:8080", "server URL")
	mailpit := flag.String("mailpit", "http://localhost:8025", "Mailpit URL (activation emails)")
	notes := flag.Int("notes", 20, "number of notes")
	editors := flag.Int("editors", 10, "editors per note")
	every := flag.Duration("every", 200*time.Millisecond, "update interval per editor")
	dur := flag.Duration("dur", 30*time.Second, "test duration")
	flag.Parse()

	run := time.Now().UnixNano()
	postJSON := func(path string, v any, want int) *http.Response {
		body, _ := json.Marshal(v)
		res, err := http.Post(*base+path, "application/json", bytes.NewReader(body))
		if err != nil || res.StatusCode != want {
			log.Fatalf("%s: %v %v", path, err, res.Status)
		}
		res.Body.Close()
		return res
	}
	// register creates an account, activates it from the emailed link and
	// signs in, returning the session cookie.
	register := func(i int) string {
		username, email := fmt.Sprintf("load%d_%d", i, run%1e9), fmt.Sprintf("load%d-%d@example.com", i, run)
		postJSON("/api/auth/register", map[string]string{"username": username, "email": email, "name": fmt.Sprintf("Load %d", i), "password": "password123"}, 201)
		postJSON("/api/auth/verify-email", map[string]string{"token": activationToken(*mailpit, email)}, 200)
		res := postJSON("/api/auth/login", map[string]string{"username": username, "password": "password123"}, 200)
		return strings.Split(res.Header.Get("Set-Cookie"), ";")[0]
	}
	post := func(cookie, path string, v any) map[string]any {
		body, _ := json.Marshal(v)
		req, _ := http.NewRequest("POST", *base+path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cookie", cookie)
		res, err := http.DefaultClient.Do(req)
		if err != nil || res.StatusCode >= 300 {
			log.Fatalf("%s: %v %v", path, err, res.Status)
		}
		defer res.Body.Close()
		var out map[string]any
		json.NewDecoder(res.Body).Decode(&out)
		return out
	}

	type editor struct{ cookie, note string }
	var all []editor
	for n := 0; n < *notes; n++ {
		owner := register(n * *editors)
		id := post(owner, "/api/notes", map[string]any{})["id"].(string)
		all = append(all, editor{owner, id})
		for e := 1; e < *editors; e++ {
			i := n**editors + e
			c := register(i)
			post(owner, "/api/notes/"+id+"/collaborators", map[string]string{"username": fmt.Sprintf("load%d_%d", i, run%1e9)})
			all = append(all, editor{c, id})
		}
	}
	log.Printf("setup done: %d editors on %d notes", len(all), *notes)

	var mu sync.Mutex
	var lat []time.Duration
	var sent, recv, errs atomic.Int64
	ctx, cancel := context.WithTimeout(context.Background(), *dur)
	defer cancel()
	wsBase := strings.Replace(*base, "http", "ws", 1)
	var wg sync.WaitGroup
	for _, ed := range all {
		wg.Add(1)
		go func(ed editor) {
			defer wg.Done()
			c, _, err := websocket.Dial(context.Background(), wsBase+"/api/notes/"+ed.note+"/ws",
				&websocket.DialOptions{HTTPHeader: http.Header{"Cookie": {ed.cookie}}})
			if err != nil {
				errs.Add(1)
				log.Printf("dial: %v", err)
				return
			}
			defer c.CloseNow()
			c.SetReadLimit(8 << 20)
			pending := make(chan time.Time, 1024)
			go func() {
				for {
					_, data, err := c.Read(context.Background())
					if err != nil {
						return
					}
					recv.Add(1)
					if len(data) >= 9 && data[0] == 3 { // ack
						t0 := <-pending
						mu.Lock()
						lat = append(lat, time.Since(t0))
						mu.Unlock()
					}
				}
			}()
			payload := make([]byte, 41)
			payload[0] = 2
			tick := time.NewTicker(*every)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					time.Sleep(time.Second) // let acks drain
					return
				case <-tick.C:
					binary.BigEndian.PutUint64(payload[1:], uint64(time.Now().UnixNano()))
					pending <- time.Now()
					if c.Write(context.Background(), websocket.MessageBinary, payload) != nil {
						errs.Add(1)
						return
					}
					sent.Add(1)
				}
			}
		}(ed)
	}
	wg.Wait()

	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	pct := func(p float64) time.Duration {
		if len(lat) == 0 {
			return 0
		}
		return lat[int(float64(len(lat)-1)*p)]
	}
	fmt.Printf("editors=%d updates_sent=%d (%.0f/s) frames_received=%d acks=%d errors=%d\n",
		len(all), sent.Load(), float64(sent.Load())/dur.Seconds(), recv.Load(), len(lat), errs.Load())
	fmt.Printf("ack latency p50=%v p95=%v p99=%v max=%v\n", pct(.5), pct(.95), pct(.99), pct(1))
}

var tokenRe = regexp.MustCompile(`#/verify\?token=(\S+)`)

// activationToken waits for the activation email to `to` in Mailpit and
// returns its token.
func activationToken(mailpit, to string) string {
	for i := 0; i < 100; i++ {
		var found struct{ Messages []struct{ ID string } }
		if res, err := http.Get(mailpit + "/api/v1/search?query=" + url.QueryEscape(`to:"`+to+`"`)); err == nil {
			json.NewDecoder(res.Body).Decode(&found)
			res.Body.Close()
		}
		if len(found.Messages) > 0 {
			var msg struct{ Text string }
			res, err := http.Get(mailpit + "/api/v1/message/" + found.Messages[0].ID)
			if err != nil {
				log.Fatalf("mailpit: %v", err)
			}
			json.NewDecoder(res.Body).Decode(&msg)
			res.Body.Close()
			if m := tokenRe.FindStringSubmatch(msg.Text); m != nil {
				tok, _ := url.QueryUnescape(m[1])
				return tok
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	log.Fatalf("no activation email for %s", to)
	return ""
}
