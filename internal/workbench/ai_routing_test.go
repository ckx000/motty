package workbench

import (
	"context"
	"github.com/vivaui/viva/gfx"
	"motty/internal/ai/llm"
	"motty/internal/ai/routing"
	"motty/internal/ai/store"
	"strings"
	"testing"
	"time"
)

type quotaModel struct{ quietModel }

func (quotaModel) Stream(context.Context, llm.Request) (<-chan llm.Event, error) {
	return nil, &llm.HTTPError{StatusCode: 429, Body: "quota"}
}
func TestAIRouteFlow(t *testing.T) {
	s, _ := panelState(t, quietModel{"OK"})
	withModel(t, s)
	db := s.ai.store
	if err := db.SaveProvider(store.Provider{ID: "b", Name: "Backup", Kind: store.KindOpenAI, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveModels("b", []store.Model{{Name: "second", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	s.options.AIProvider = func(p store.Provider) llm.Provider {
		if p.ID == "p" {
			return quotaModel{}
		}
		return quietModel{"OK"}
	}
	s.reloadAI()
	s.setAIPanelOpen(true)
	s.routePin(routeModel{ID: "p", Name: "gpt-x"})
	r := &s.ai.routes
	r.Policy.Fail = routing.Auto
	r.Policy.Backup = []routeModel{{ID: "b", Name: "second"}}
	s.ai.input.Insert("test")
	if !s.aiSend() {
		t.Fatal(s.ai.notice)
	}
	wait := func(until func() bool) {
		t.Helper()
		end := time.Now().Add(3 * time.Second)
		for !until() {
			s.Wake()
			time.Sleep(time.Millisecond)
			if time.Now().After(end) {
				t.Fatalf("timeout %v %v", s.ai.notice, r.Log)
			}
		}
	}
	wait(func() bool { return r.pending != nil })
	paintAt(s, panelWide)
	if r.pending.remaining == 0 {
		t.Fatal("no countdown")
	}
	s.aiTrackPointer(gfx.PointerEvent{Kind: gfx.PointerDown, Target: hitAIInput})
	if r.pending.remaining != 0 {
		t.Fatal("countdown not cancelled")
	}
	s.routeAccept(r.pending, false)
	wait(func() bool { return s.ai.run == nil })
	paintAt(s, panelWide)
	if s.ai.modelName != "second" || r.session.Original.ID != "p" || len(s.ai.history) != 2 {
		t.Fatal(s.ai.modelName, r.session, len(s.ai.history))
	}
	s.aiNewConversation()
	if s.ai.modelName == "second" {
		t.Fatal("leaked model")
	}
}
func TestAIRouteSettings(t *testing.T) {
	s, _ := panelState(t, quietModel{})
	withModel(t, s)
	s.Click(hitSettings)
	s.selectSettingsCategory(settingsAssistant)
	s.selectSettingsTab(settingsTabAIRoutes)
	r := &s.ai.routes
	r.Policy.Advanced = true
	r.Policy.Rules = []routing.Rule{{Name: "quota"}, {Name: "timeout"}}
	r.Policy.Slots = []routing.Slot{{Start: "01:00", End: "02:00"}}
	for i := 0; i < 4; i++ {
		r.editor.tab = i
		paintAt(s, panelWide)
	}
	if r.editor.draft == nil {
		t.Fatal("routing page missing")
	}
}

func TestAIRouteChainAndReturn(t *testing.T) {
	s, _ := panelState(t, quietModel{"ok"})
	withModel(t, s)
	s.setAIPanelOpen(true)
	a, b, c := routeModel{ID: "p", Name: "gpt-x"}, routeModel{ID: "p", Name: "b"}, routeModel{ID: "p", Name: "c"}
	if err := s.ai.store.SaveModels("p", []store.Model{{Name: a.Name, Enabled: true}, {Name: b.Name, Enabled: true}, {Name: c.Name, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	s.reloadAI()
	s.routePin(a)
	r := &s.ai.routes
	r.Policy.Fail = routing.Auto
	r.Policy.Probe = true
	r.Policy.Return = true
	for _, m := range []routeModel{b, c} {
		r.pending = &routePrompt{source: s.routeCurrent(), target: m, kind: "fail"}
		s.routeAccept(r.pending, false)
		if r.session.Original != a || s.routeCurrent() != m {
			t.Fatal(r.session)
		}
	}
	r.session.Recovered = true
	r.session.Locked = true
	s.ai.run = &aiRun{}
	s.routeIdle()
	if r.pending != nil {
		t.Fatal("prompt during agent run")
	}
	s.ai.run = nil
	s.routeIdle()
	if r.pending == nil || s.routeCurrent() != c {
		t.Fatal("lock ignored")
	}
	s.routeAccept(r.pending, false)
	if s.routeCurrent() != a || r.session.Kind != "" {
		t.Fatal(r.session)
	}
}

func TestAIRouteDialogDraft(t *testing.T) {
	s, _ := panelState(t, quietModel{})
	withModel(t, s)
	s.Click(hitSettings)
	s.selectSettingsCategory(settingsAssistant)
	s.selectSettingsTab(settingsTabAIRoutes)
	r := &s.ai.routes
	r.Policy.Advanced = true
	r.Policy.Rules = []routing.Rule{{Name: "limited", Status: "429", Targets: []routeModel{{ID: "p", Name: "gpt-x"}}}}
	paintAt(s, panelWide)
	s.openRouteRule(0)
	paintAt(s, panelWide)
	d := &r.editor.rule.value
	d.Targets[0].Name = "discard"
	d.Conditions[0].Value = "500"
	s.aiCloseDialog()
	s.applyRouteChanges()
	if r.Policy.Rules[0].Targets[0].Name != "gpt-x" || r.Policy.Rules[0].Status != "429" {
		t.Fatal("cancel changed rule")
	}
	r.editor.draft.Delay = 37
	s.applyRouteChanges()
	r.loaded = false
	r.Policy = routing.Default()
	s.loadRoutes()
	if r.Policy.Delay != 37 {
		t.Fatal("setting did not persist")
	}
}

func TestAIRouteFastFailure(t *testing.T) {
	s, _ := panelState(t, quotaModel{})
	withModel(t, s)
	s.setAIPanelOpen(true)
	a, b := routeModel{ID: "p", Name: "gpt-x"}, routeModel{ID: "p", Name: "second"}
	if err := s.ai.store.SaveModels("p", []store.Model{{Name: a.Name, Enabled: true}, {Name: b.Name, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	s.reloadAI()
	s.routePin(a)
	r := &s.ai.routes
	wait := func(done func() bool) {
		t.Helper()
		end := time.Now().Add(4 * time.Second)
		for !done() {
			s.Wake()
			time.Sleep(5 * time.Millisecond)
			if time.Now().After(end) {
				t.Fatalf("timeout: %+v, %+v", r.pending, r.Log)
			}
		}
	}
	s.ai.input.Insert("once")
	if !s.aiSend() {
		t.Fatal(s.ai.notice)
	}
	for i := 0; i < 2; i++ {
		wait(func() bool { return s.ai.run == nil })
		if r.retry == nil || len(s.ai.history) != 1 {
			t.Fatal("retry lost or user message repeated", i)
		}
		s.ai.pendingRun = r.retry
		if i == 1 {
			r.Policy.Fail = routing.Auto
			r.Policy.Advanced = true
			r.Policy.Delay = 1
			r.Policy.Probe = true
			r.Policy.Return = true
			r.Policy.Interval = 4
			r.Policy.Rules = []routing.Rule{{Name: "quota", Status: "429", Minutes: 1, Targets: []routeModel{b}}}
		}
		if !s.aiSendRequest(false, r.retry, false) {
			t.Fatal(s.ai.notice)
		}
	}
	wait(func() bool { return r.pending != nil })
	s.aiTrackPointer(gfx.PointerEvent{Kind: gfx.PointerUp, Target: hitAISend})
	paintAt(s, panelWide)
	if r.pending.remaining != 1 {
		t.Fatalf("countdown %+v", r.pending)
	}
	if status, _ := s.aiRunStatusText(); !strings.Contains(status, s.messages.AIPanel.StatusFailed) {
		t.Fatal(status)
	}
	wait(func() bool { return s.ai.run == nil })
	if s.routeCurrent() != b || time.Until(r.session.Next) < 55*time.Second || time.Until(r.session.Next) > time.Minute {
		t.Fatalf("transfer %+v", r.session)
	}
	r.retry = nil
	s.routeIdle()
	if r.probing[a] {
		t.Fatal("early probe")
	}
	r.session.Recovered = true
	clear(r.Cooling)
	s.routeIdle()
	if r.pending == nil || r.pending.remaining != 1 {
		t.Fatal("missing return countdown")
	}
	wait(func() bool { return s.routeCurrent() == a })
}
