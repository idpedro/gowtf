package sendmailtest

import (
	"net"
	"net/textproto"
	"slices"
	"strings"
	"sync"
	"testing"
)

type Reply string

const (
	Drop   Reply = "drop"
	Silent Reply = "silent"
)

// Script is how the server answers one connection; an empty Reply is the positive one.
type Script struct {
	Greeting, Mail, Rcpt, Data, End, Quit Reply
}

type Session struct {
	From, To string
	Message  string
	Ended    bool
}

type Server struct {
	Addr string

	ln      net.Listener
	scripts []Script
	done    chan struct{}
	wg      sync.WaitGroup

	mu       sync.Mutex
	sessions []*Session
	conns    []net.Conn
}

// NewServer answers the nth connection with the nth script, and the ones after the last with the last.
func NewServer(t testing.TB, scripts ...Script) *Server {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if len(scripts) == 0 {
		scripts = []Script{{}}
	}
	s := &Server{Addr: ln.Addr().String(), ln: ln, scripts: scripts, done: make(chan struct{})}
	s.wg.Go(s.accept)
	t.Cleanup(func() {
		close(s.done)
		_ = ln.Close()
		s.mu.Lock()
		for _, c := range s.conns {
			_ = c.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
	})
	return s
}

func (s *Server) Sessions() []Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Session, len(s.sessions))
	for i, sess := range s.sessions {
		out[i] = *sess
	}
	return out
}

func (s *Server) Delivered() []Session {
	return slices.DeleteFunc(s.Sessions(), func(sess Session) bool { return !sess.Ended })
}

func (s *Server) accept() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		sess := &Session{}
		s.sessions = append(s.sessions, sess)
		s.conns = append(s.conns, conn)
		script := s.scripts[min(len(s.sessions), len(s.scripts))-1]
		s.mu.Unlock()
		s.wg.Go(func() { s.serve(conn, script, sess) })
	}
}

func (s *Server) serve(conn net.Conn, script Script, sess *Session) {
	defer func() { _ = conn.Close() }()
	tp := textproto.NewConn(conn)
	if !s.reply(tp, script.Greeting, "220 fake ESMTP") {
		return
	}
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		verb, arg, _ := strings.Cut(line, " ")
		var ok bool
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			ok = s.reply(tp, "", "250 fake")
		case "MAIL":
			s.record(func() { sess.From = arg })
			ok = s.reply(tp, script.Mail, "250 sender ok")
		case "RCPT":
			s.record(func() { sess.To = arg })
			ok = s.reply(tp, script.Rcpt, "250 recipient ok")
		case "DATA":
			ok = s.data(tp, script, sess)
		case "QUIT":
			s.reply(tp, script.Quit, "221 bye")
			return
		default:
			ok = s.reply(tp, "", "250 ok")
		}
		if !ok {
			return
		}
	}
}

func (s *Server) data(tp *textproto.Conn, script Script, sess *Session) bool {
	if !s.reply(tp, script.Data, "354 end with a dot") {
		return false
	}
	if script.Data != "" && !strings.HasPrefix(string(script.Data), "354") {
		return true
	}
	msg, err := tp.ReadDotBytes()
	if err != nil {
		return false
	}
	s.record(func() { sess.Message, sess.Ended = string(msg), true })
	return s.reply(tp, script.End, "250 queued")
}

func (s *Server) reply(tp *textproto.Conn, r Reply, positive string) bool {
	switch r {
	case "":
		r = Reply(positive)
	case Drop:
		return false
	case Silent:
		<-s.done
		return false
	}
	return tp.PrintfLine("%s", r) == nil
}

func (s *Server) record(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}
