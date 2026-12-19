package workbench

import (
	"fmt"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"motty/internal/ai/routing"
	"motty/internal/ai/store"
	"time"
)

var hitRouteTarget = tree.ID(aiPanelHits, "route-target")

func (r *aiRouting) canLock() bool {
	return r.Policy.Fail == routing.Auto || r.Policy.Schedule == routing.Auto || r.Policy.Return && r.Policy.Fail != routing.Off
}
func (s *State) routeModels(groups bool) []routeModel {
	var out []routeModel
	for _, p := range s.aiMenuProviders() {
		provider, _ := s.aiProviderByID(p.id)
		if store.IsCLIKind(provider.Kind) {
			continue
		}
		if groups {
			out = append(out, routeModel{ID: p.id})
		}
		for _, m := range p.models {
			out = append(out, routeModel{ID: p.id, Name: m.name})
		}
	}
	return out
}
func (s *State) routeChip(box ui.Box) ui.Box {
	r := &s.ai.routes
	x := r.session
	t := s.noteText
	if x.Kind == "" || x.Current != s.routeCurrent() {
		return box
	}
	kind := t("Schedule", "时段路由")
	status := ""
	if x.Kind == "fail" {
		kind = t("Failover", "故障转移")
		switch {
		case r.probing[x.Original]:
			status = t("Checking", "正在探测")
		case x.Recovered:
			status = t("Check passed", "检测通过")
		case r.cooling(x.Original).After(time.Now()):
			status = t("Cooling down ", "冷却中 ") + time.Until(r.cooling(x.Original)).Round(time.Second).String()
		case x.Attempts > 0:
			status = t("Check failed", "检测失败")
		}
	}
	tip := fmt.Sprintf("%s %s\n%s %s\n%s · %s · %s\n%s", t("Current", "当前模型"), s.routeLabel(x.Current), t("Original", "原模型"), s.routeLabel(x.Original), kind, x.Reason, x.Since.Format("15:04:05"), status)
	return box.Tooltip(tip).DrawOver(func(d *ui.DrawContext) {
		b := d.Rect
		for i := float32(9); i < b.Width-10; i += 6 {
			d.Canvas.Fill(gfx.Rect{X: b.X + i, Y: b.Y + b.Height - 2, Width: 3, Height: 1}, d.Fade(s.pal.muted))
		}
	})
}
func (s *State) routeMenu(menu *ui.MenuItems) {
	a := &s.ai
	r := &a.routes
	x := &r.session
	t := s.noteText
	if x.Kind != "" {
		menu.Sub(t("Original: ", "原模型：")+x.Original.Name, func(sub *ui.MenuItems) {
			check := x.Kind == "fail" && !x.Recovered
			label := t("Switch back", "切回原模型")
			if check {
				label = t("Check original now", "立即检查原模型")
				if x.Attempts > 0 {
					label = t("Check again", "重新检查原模型")
				}
			}
			if r.probing[x.Original] {
				label = t("Checking…", "正在检查…")
			}
			if sub.Item(label).Disabled(r.probing[x.Original] || !s.routeAvailable(x.Original) || a.run != nil).Clicked() {
				if check {
					x.Attempts = 0
					x.Dismissed = false
					s.routeProbe(x.Original)
				} else {
					s.routeCancel()
					q := &routePrompt{kind: "return", source: s.routeCurrent(), target: x.Original}
					r.pending = q
					s.routeAccept(q, false)
				}
			}
			if sub.Item(t("Routing history", "查看转移记录")).Clicked() {
				r.editor.tab = 3
				r.editor.only = true
				s.after(func() { s.openSettingsCategory(settingsAssistant); s.selectSettingsTab(settingsTabAIRoutes) })
			}
		})
	}
	if r.canLock() && menu.Item(t("Lock current model", "锁定当前模型")).Chosen(x.Locked).Clicked() {
		x.Locked = !x.Locked
		x.Current = s.routeCurrent()
		s.routePause()
		s.saveRoutes()
	}
}
func (s *State) routeBanner() {
	a := &s.ai
	r := &a.routes
	t := s.noteText
	if a.panel.history {
		s.routePause()
		return
	}
	if r.Policy.Schedule != routing.Off || r.session.Kind == "fail" && r.Policy.Fail != routing.Off {
		if r.wake == nil {
			wait := 15 * time.Second
			if next := time.Until(r.session.Next); r.Policy.Probe && next > 0 && next < wait {
				wait = next
			}
			r.wake = time.AfterFunc(wait, func() { s.aiPost(func(st *State) { st.ai.routes.wake = nil; st.routeIdle() }) })
		}
		s.routeIdle()
	}
	q := r.pending
	if q == nil {
		if retry := r.retry; retry != nil && a.run == nil && a.pendingRun == nil {
			ui.Row().PadX(aiComposerMargin).Children(func() {
				label := t("Retry", "重新发送")
				wait := time.Until(r.retryAfter)
				if wait > 0 {
					label = t("Retry shortly", "请稍后重试")
				}
				if ui.Button(label).Small().Disabled(wait > 0).Clicked() {
					s.after(func() {
						if a.run != nil || r.retry != retry || time.Now().Before(r.retryAfter) {
							return
						}
						r.retryAfter = time.Now().Add(3 * time.Second)
						time.AfterFunc(3*time.Second, func() { s.aiPost(func(*State) {}) })
						retry.stats = aiRunStats{startedAt: s.now()}
						a.pendingRun = retry
						if !s.aiSendRequest(false, retry, false) {
							a.pendingRun = nil
						}
					})
				}
			})
		}
		return
	}
	ui.Divider().Background(s.pal.line)
	ui.Column().Pad(8).Gap(4).Shrink(0).Children(func() {
		title := t("Scheduled model", "时段路由")
		if q.kind == "fail" {
			title = t("Request failed", "请求失败")
		} else if q.kind == "return" {
			title = t("Switch back?", "切回原模型？")
		}
		ui.Row().Gap(6).Items(ui.Center).Children(func() {
			ui.Text(title + " · " + q.reason).Ellipsis().Grow(1)
			if q.details != "" && ui.Button(t("Details", "详情")).Small().Clicked() {
				s.routePause()
				q.expanded = !q.expanded
			}
		})
		if q.manualReason != "" {
			ui.Wrap(q.manualReason).Color(s.pal.muted)
		}
		if q.expanded {
			ui.Paragraph(q.details, 3)
		}
		if q.partial {
			ui.Wrap(t("Partial reply. Retry will regenerate this step.", "回答中断，重试将重新生成当前步骤。"))
		}
		if q.source.ID != q.target.ID {
			ui.Wrap(t("Context goes to another provider. Cache may miss.", "上下文将发送给另一服务商，可能无法复用缓存。"))
		}
		if q.kind == "return" {
			ui.Text(s.routeLabel(q.target)).Ellipsis()
		} else {
			if c := ui.Canvas(); c != nil && (c.Pressed() == hitRouteTarget || c.Clicked(hitRouteTarget)) {
				s.routePause()
			}
			if ui.Select(&q.target, s.routeModels(false), s.routeLabel, ui.WithID(hitRouteTarget)).FillWidth().Changed() {
				s.routePause()
			}
		}
		ui.Row().Gap(6).Children(func() {
			if q.remaining > 0 {
				ui.Text(fmt.Sprintf(t("Switch in %ds", "%d 秒后切换"), q.remaining)).Grow(1).Ellipsis()
			}
			if ui.Button(s.messages.Cancel).Small().Clicked() {
				s.routeCancel()
				s.saveRoutes()
			}
			label := t("Switch", "切换")
			if q.kind == "fail" {
				label = t("Switch and retry", "切换并继续")
				if q.source == q.target {
					label = t("Retry", "重试")
				}
			}
			if ui.Button(label).Small().Primary().Disabled(!s.routeAvailable(q.target)).Clicked() {
				s.routeAccept(q, false)
			}
		})
	})
}
