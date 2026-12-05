package mdns_test

import (
	"context"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"github.com/jroedel/scanner/foundation/mdns"
)

// responder is a fake mDNS responder on loopback. It answers a one-shot query
// as a real one does, by unicast to the port the query came from, from the
// records it was given; with brief, it answers a PTR with the PTR alone, as
// some devices do, so the querier has to ask for the rest.
type responder struct {
	conn    *net.UDPConn
	records []dnsmessage.Resource
	brief   bool

	mu    sync.Mutex
	asked []dnsmessage.Question
}

func newResponder(t *testing.T, brief bool, records ...dnsmessage.Resource) *responder {
	t.Helper()

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}

	r := &responder{conn: conn, records: records, brief: brief}
	t.Cleanup(func() { conn.Close() })

	go r.serve()

	return r
}

func (r *responder) addr() string { return r.conn.LocalAddr().String() }

func (r *responder) questions() []dnsmessage.Question {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}

func (r *responder) serve() {
	buf := make([]byte, 9000)

	for {
		n, from, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}

		var q dnsmessage.Message
		if q.Unpack(buf[:n]) != nil {
			continue
		}

		r.mu.Lock()
		r.asked = append(r.asked, q.Questions...)
		r.mu.Unlock()

		resp := dnsmessage.Message{Header: dnsmessage.Header{Response: true, Authoritative: true}}

		for _, qq := range q.Questions {
			for _, rr := range r.records {
				if !strings.EqualFold(rr.Header.Name.String(), qq.Name.String()) || rr.Header.Type != qq.Type {
					continue
				}

				resp.Answers = append(resp.Answers, rr)

				if qq.Type == dnsmessage.TypePTR && !r.brief {
					resp.Additionals = append(resp.Additionals, r.about(rr.Body.(*dnsmessage.PTRResource).PTR)...)
				}
			}
		}

		if len(resp.Answers) == 0 {
			continue
		}

		b, err := resp.Pack()
		if err != nil {
			panic(err)
		}

		r.conn.WriteToUDP(b, from)
	}
}

// about is every record owned by the instance, and the address of its host.
func (r *responder) about(inst dnsmessage.Name) []dnsmessage.Resource {
	var out []dnsmessage.Resource
	var host string

	for _, rr := range r.records {
		if strings.EqualFold(rr.Header.Name.String(), inst.String()) {
			out = append(out, rr)
			if srv, ok := rr.Body.(*dnsmessage.SRVResource); ok {
				host = srv.Target.String()
			}
		}
	}

	for _, rr := range r.records {
		if host != "" && strings.EqualFold(rr.Header.Name.String(), host) && rr.Header.Type == dnsmessage.TypeA {
			out = append(out, rr)
		}
	}

	return out
}

func name(s string) dnsmessage.Name { return dnsmessage.MustNewName(s) }

func hdr(n string, t dnsmessage.Type) dnsmessage.ResourceHeader {
	// The cache-flush bit, as real responders set it on unique records.
	return dnsmessage.ResourceHeader{Name: name(n), Type: t, Class: dnsmessage.ClassINET | 1<<15, TTL: 120}
}

func a(host string, ip [4]byte) dnsmessage.Resource {
	return dnsmessage.Resource{Header: hdr(host, dnsmessage.TypeA), Body: &dnsmessage.AResource{A: ip}}
}

// device is the records a device announces for one service type.
func device(instance, typ, host string, port uint16, txt ...string) []dnsmessage.Resource {
	full := instance + "." + typ + ".local."

	return []dnsmessage.Resource{
		{Header: hdr(typ+".local.", dnsmessage.TypePTR), Body: &dnsmessage.PTRResource{PTR: name(full)}},
		{Header: hdr(full, dnsmessage.TypeSRV), Body: &dnsmessage.SRVResource{Target: name(host), Port: port}},
		{Header: hdr(full, dnsmessage.TypeTXT), Body: &dnsmessage.TXTResource{TXT: txt}},
	}
}

func resolver(r *responder) *mdns.Resolver {
	return &mdns.Resolver{Addr: r.addr(), Wait: 150 * time.Millisecond}
}

func TestANameIsResolved(t *testing.T) {
	r := newResponder(t, false, a("scanner-a.local.", [4]byte{192, 0, 2, 92}))

	got, err := resolver(r).Resolve(t.Context(), "scanner-a.local")
	if err != nil {
		t.Fatal(err)
	}

	if want := []netip.Addr{netip.MustParseAddr("192.0.2.92")}; !slices.Equal(got, want) {
		t.Errorf("resolved %v, want %v", got, want)
	}

	q := r.questions()
	if len(q) == 0 || q[0].Type != dnsmessage.TypeA || q[0].Class&(1<<15) == 0 {
		t.Errorf("asked %+v; want an A question with the unicast-response bit", q)
	}
}

func TestANameNothingAnswersForIsNotFound(t *testing.T) {
	r := newResponder(t, false)

	start := time.Now()
	_, err := resolver(r).Resolve(t.Context(), "absent.local")

	if err == nil || !strings.Contains(err.Error(), "nothing on the network answered") {
		t.Errorf("err = %v", err)
	}

	if len(r.questions()) != 3 {
		t.Errorf("asked %d times, want 3", len(r.questions()))
	}

	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestScannersAreListed(t *testing.T) {
	recs := slices.Concat(
		device("Scanner A [00E5C1]", "_uscans._tcp", "scanner-a.local.", 443, "rs=eSCL", "ty=Example Scanner ES-1", "UUID=00000000-0000-4000-8000-00000000e5c1"),
		device("Scanner B", "_uscans._tcp", "scanner-b.local.", 8443, "rs=eSCL"),
		[]dnsmessage.Resource{
			a("scanner-a.local.", [4]byte{192, 0, 2, 92}),
			a("scanner-b.local.", [4]byte{192, 0, 2, 7}),
		},
	)

	for _, brief := range []bool{false, true} {
		r := newResponder(t, brief, recs...)

		got, err := resolver(r).Browse(t.Context(), "_uscans._tcp")
		if err != nil {
			t.Fatal(err)
		}

		if len(got) != 2 {
			t.Fatalf("brief %v: found %+v; want two scanners", brief, got)
		}

		sa := got[0]
		if sa.Instance != "Scanner A [00E5C1]" || sa.Host != "scanner-a.local" || sa.Port != 443 ||
			sa.TXT["rs"] != "eSCL" || sa.TXT["ty"] != "Example Scanner ES-1" || sa.TXT["uuid"] != "00000000-0000-4000-8000-00000000e5c1" ||
			!slices.Equal(sa.Addrs, []netip.Addr{netip.MustParseAddr("192.0.2.92")}) {
			t.Errorf("brief %v: scanner A is %+v", brief, sa)
		}

		if got[1].Host != "scanner-b.local" || got[1].Port != 8443 {
			t.Errorf("brief %v: the second scanner is %+v", brief, got[1])
		}
	}
}

// A .local name is resolved by mDNS and then dialled; any other name is left
// to the system.
func TestTheDialerResolvesLocalNames(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			io.WriteString(c, "hello")
			c.Close()
		}
	}()

	r := newResponder(t, false, a("scanner-b.local.", [4]byte{127, 0, 0, 1}))
	dial := resolver(r).Dialer(nil)

	_, port, _ := net.SplitHostPort(ln.Addr().String())

	for _, addr := range []string{"scanner-b.local:" + port, "127.0.0.1:" + port} {
		c, err := dial(t.Context(), "tcp", addr)
		if err != nil {
			t.Fatalf("%s: %v", addr, err)
		}

		b, _ := io.ReadAll(c)
		c.Close()

		if string(b) != "hello" {
			t.Errorf("%s: read %q", addr, b)
		}
	}

	if n := len(r.questions()); n != 1 {
		t.Errorf("%d questions; want one, for the .local name only", n)
	}
}

func TestIsLocal(t *testing.T) {
	for host, want := range map[string]bool{
		"scanner-a.local": true, "scanner.LOCAL.": true,
		"192.0.2.92": false, "scanner.example": false, "local": false, "notlocal": false,
	} {
		if mdns.IsLocal(host) != want {
			t.Errorf("IsLocal(%q) = %v", host, !want)
		}
	}
}

// A browse whose context ends while it is still listening returns what had
// answered, not nothing: a page bounded at ten seconds lists what it heard.
func TestABrowseCutShortKeepsWhatAnswered(t *testing.T) {
	r := newResponder(t, false, slices.Concat(
		device("Scanner A [00E5C1]", "_uscans._tcp", "scanner-a.local.", 443, "rs=eSCL"),
		[]dnsmessage.Resource{a("scanner-a.local.", [4]byte{192, 0, 2, 92})},
	)...)

	// Three rounds of 150ms would take 450ms; the context ends during the
	// second.
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()

	got, err := resolver(r).Browse(ctx, "_uscans._tcp")
	if err != nil {
		t.Fatalf("err = %v, want what answered and no error", err)
	}

	if len(got) != 1 || got[0].Host != "scanner-a.local" {
		t.Errorf("found %+v, want scanner A", got)
	}
}
