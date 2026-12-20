package httpapi

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

const maxMessageRunes = 4000

func (s *server) createConversation(w http.ResponseWriter, r *http.Request) {
	c, err := s.Convs.Create(r.Context(), session(r).Principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeView(w, r, c.ID)
}

func (s *server) latestConversation(w http.ResponseWriter, r *http.Request) {
	c, err := s.Convs.Latest(r.Context(), session(r).Principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeView(w, r, c.ID)
}

func (s *server) getConversation(w http.ResponseWriter, r *http.Request) {
	s.writeView(w, r, r.PathValue("id"))
}

func (s *server) writeView(w http.ResponseWriter, r *http.Request, id string) {
	v, err := s.Agent.View(r.Context(), session(r), id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *server) sendMessage(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Text string `json:"text"`
	}
	if err := decode(r, &in); err != nil {
		s.fail(w, r, err)
		return
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" {
		s.fail(w, r, badInput("訊息不能是空的"))
		return
	}
	if utf8.RuneCountInString(in.Text) > maxMessageRunes {
		s.fail(w, r, badInput("訊息太長了"))
		return
	}
	v, err := s.Agent.Send(r.Context(), session(r), r.PathValue("id"), in.Text)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *server) decide(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Reason string `json:"reason"`
		}
		if !approve && r.ContentLength != 0 {
			if err := decode(r, &in); err != nil {
				s.fail(w, r, err)
				return
			}
		}
		if utf8.RuneCountInString(in.Reason) > 500 {
			s.fail(w, r, badInput("理由太長了"))
			return
		}
		v, err := s.Agent.Decide(r.Context(), session(r), r.PathValue("id"), approve, strings.TrimSpace(in.Reason))
		if err != nil {
			s.fail(w, r, err)
			return
		}
		writeJSON(w, 200, v)
	}
}
