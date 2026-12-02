package core

import (
	"strings"
	"testing"
	"time"
)

func hongguoTestState() *hongguoPlaybackRouteState {
	return &hongguoPlaybackRouteState{health: map[hongguoPlaybackRoute]hongguoPlaybackHealth{}}
}

func TestHongguoPlaybackEmptyBodyParksDoorForThirtySeconds(t *testing.T) {
	state := hongguoTestState()
	player := hongguoPlaybackRoutes()[0]
	state.failed(player, 1_000, true)
	if !state.parked(player, 1_000+hongguoPlaybackEmptyCooldown-1) {
		t.Fatal("空体后应立即进入 30s 冷却")
	}
	if state.parked(player, 1_000+hongguoPlaybackEmptyCooldown) {
		t.Fatal("冷却到期后应恢复可用")
	}
	state.success(player, 2_000)
	if state.parked(player, 2_000) {
		t.Fatal("成功后应清除冷却")
	}
	if plan := state.plan(3_000, false); len(plan) == 0 || plan[0] != player {
		t.Fatalf("最近成功的门应排在第一，实际 %v", plan)
	}
}

func TestHongguoPlaybackNonEmptyFailureOnlyParksBriefly(t *testing.T) {
	state := hongguoTestState()
	model := hongguoPlaybackRoutes()[2]
	state.failed(model, 10_000, false)
	if !state.parked(model, 10_000) {
		t.Fatal("非空失败也应短暂冷却")
	}
	if state.parked(model, 10_000+hongguoPlaybackErrorCooldown) {
		t.Fatal("非空失败应在 5s 后恢复")
	}
	state.failed(model, 10_000, false)
	if state.exhausted(10_000) {
		t.Fatal("只有空体才算 exhausted")
	}
}

func TestHongguoPlaybackSpeculativePlanNeverProbesCoolingDoor(t *testing.T) {
	state := hongguoTestState()
	now := 1 * time.Millisecond
	for _, route := range hongguoPlaybackRoutes() {
		state.failed(route, 0, true)
	}
	if plan := state.plan(now, true); len(plan) != 0 {
		t.Fatalf("预取不应探测冷却中的门，实际 %v", plan)
	}
	if plan := state.plan(now, false); len(plan) != len(hongguoPlaybackRoutes()) {
		t.Fatalf("前台应拿到全部冷却门作为兜底，实际 %v", plan)
	}
	if !state.exhausted(now) {
		t.Fatal("全部门空体且冷却时应为 exhausted")
	}
}

func TestHongguoPlaybackForegroundPlanOrdersCoolingDoorsByRecovery(t *testing.T) {
	state := hongguoTestState()
	all := hongguoPlaybackRoutes()
	for index, route := range all {
		failedAt := time.Duration(5_000 + index*1_000)
		if index == len(all)-1 {
			failedAt = 0
		}
		state.failed(route, failedAt, true)
	}
	expected := append([]hongguoPlaybackRoute{all[len(all)-1]}, all[:len(all)-1]...)
	plan := state.plan(8_000, false)
	if len(plan) != len(expected) {
		t.Fatalf("恢复顺序长度不一致：%v", plan)
	}
	for index := range expected {
		if plan[index] != expected[index] {
			t.Fatalf("第 %d 个门应为 %v，实际 %v", index, expected[index], plan[index])
		}
	}
}

func TestHongguoPlaybackExhaustedNeedsEveryDoorEmptyAndBlocked(t *testing.T) {
	state := hongguoTestState()
	all := hongguoPlaybackRoutes()
	for _, route := range all[:len(all)-1] {
		state.failed(route, 0, true)
	}
	if state.exhausted(1) {
		t.Fatal("还有一门未空体时不应 exhausted")
	}
	state.failed(all[len(all)-1], 0, true)
	if !state.exhausted(1) {
		t.Fatal("全部门空体后应为 exhausted")
	}
}

func TestHongguoPlaybackRotationNeedsTwoEmptyRoundsAndForeground(t *testing.T) {
	state := hongguoTestState()
	state.noteRound(true)
	if state.rotateDue(1_000, false) {
		t.Fatal("一轮全空不足以轮换")
	}
	if state.rotateDue(1_000, true) {
		t.Fatal("预取永不轮换身份")
	}
	state.noteRound(true)
	if !state.rotateDue(1_000, false) {
		t.Fatal("两轮全空后前台应可轮换")
	}
	state.noteRound(false)
	if state.rotateDue(1_000, false) {
		t.Fatal("非空轮次应清零空轮计数")
	}
}

func TestHongguoPlaybackRotationCooldownFollowsResult(t *testing.T) {
	state := hongguoTestState()
	state.noteRound(true)
	state.noteRound(true)

	state.noteRotate(5_000, false)
	if state.rotateDue(5_000+hongguoPlaybackRotateFailed-1, false) {
		t.Fatal("轮换失败应冷却 5s")
	}
	if !state.rotateDue(5_000+hongguoPlaybackRotateFailed, false) {
		t.Fatal("5s 后应允许重试")
	}
	if state.rotations != 0 {
		t.Fatal("失败的轮换不应计数")
	}

	state.noteRotate(20_000, true)
	if state.rotateDue(20_000+hongguoPlaybackRotateSettled-1, false) {
		t.Fatal("成功轮换应冷却 30s")
	}
	if !state.rotateDue(20_000+hongguoPlaybackRotateSettled, false) {
		t.Fatal("30s 后应允许再次轮换")
	}
	if state.rotations != 1 {
		t.Fatalf("成功轮换应计数一次，实际 %d", state.rotations)
	}
}

func TestHongguoPlaybackBeginRotateClaimsOneSlot(t *testing.T) {
	state := hongguoTestState()
	state.noteRound(true)
	state.noteRound(true)
	if !state.beginRotate(1_000) {
		t.Fatal("满足条件时应能占用轮换名额")
	}
	if state.rotationPaced(2_000, false) {
		t.Fatal("轮换进行中不应再次放行")
	}
	if state.beginRotate(2_000) {
		t.Fatal("并发调用不应重复占用")
	}
	state.noteRotate(2_000, true)
	if !state.rotationPaced(2_000+hongguoPlaybackRotateSettled, false) {
		t.Fatal("轮换结束后应按冷却放行")
	}
}

func TestHongguoPlaybackRouteTagsStayShortAndAddressFree(t *testing.T) {
	expected := []string{"anon", "v5", "model-a", "model-c", "tab-b"}
	routes := hongguoPlaybackRoutes()
	if len(routes) != len(expected) {
		t.Fatalf("门数量应为 %d，实际 %d", len(expected), len(routes))
	}
	for index, route := range routes {
		if route.tag() != expected[index] {
			t.Fatalf("第 %d 个 tag 应为 %s，实际 %s", index, expected[index], route.tag())
		}
		if !strings.HasPrefix(route.host(), "https://api5-normal-") {
			t.Fatalf("门 host 应为官方 api5 域名，实际 %s", route.host())
		}
	}
	if routes[2].host() == routes[3].host() {
		t.Fatal("video_model 门 a/c 两站应不同 host")
	}
	if routes[0].host() != routes[1].host() {
		t.Fatal("匿名门与 v5 门应共用官方 a 站")
	}
}
