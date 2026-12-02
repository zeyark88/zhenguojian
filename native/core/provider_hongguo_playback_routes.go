package core

import (
	"sort"
	"sync"
	"time"
)

// 红果播放门健康与身份轮换节奏。
//
// 移植自 ch6vip/novel-sound 的 upstream/playback_routes.rs（其本身源自
// N3urda/hongguoTV 的 PlaybackRoutes/streamLadder）：每条取流门单独记健康，
// 空体冷却 30s，非空失败只冷却 5s；连续两轮全部空体才允许一次前台身份轮换，
// 轮换本身还有冷却，避免把设备池打穿。
const (
	hongguoPlaybackEmptyCooldown     = 30 * time.Second
	hongguoPlaybackErrorCooldown     = 5 * time.Second
	hongguoPlaybackRotateSettled     = 30 * time.Second
	hongguoPlaybackRotateFailed      = 5 * time.Second
	hongguoPlaybackEmptyRotateRounds = 2
)

type hongguoPlaybackDoor int

const (
	// 匿名 V5 门：mini-reel 设备档案 + 完整 Medusa/Gorgon 信封。
	hongguoPlaybackAnonymous hongguoPlaybackDoor = iota
	// v5 签名的 multi_video_model/player/v1 门。
	hongguoPlaybackV5
	// v5 签名的 video_model/v1 官方单集门（a/c 两站）。
	hongguoPlaybackModel
	// v5 签名的 GET video_tab 门（b 站）。
	hongguoPlaybackTab
)

var (
	// 匿名门与 v5 门共用官方 a 站，与 novel-sound 的 V5_PLAYER_HOST 一致。
	hongguoPlaybackV5Hosts = []string{
		"https://api5-normal-sinfonlinea.fqnovel.com",
	}
	hongguoPlaybackModelHosts = []string{
		"https://api5-normal-sinfonlinea.fqnovel.com",
		"https://api5-normal-sinfonlinec.fqnovel.com",
	}
	// video_tab 门实测 hl/lf 两站一律返回空体，只保留 b 站。
	hongguoPlaybackTabHosts = []string{
		"https://api5-normal-sinfonlineb.fqnovel.com",
	}
)

type hongguoPlaybackRoute struct {
	door      hongguoPlaybackDoor
	hostIndex uint8
}

func (route hongguoPlaybackRoute) host() string {
	switch route.door {
	case hongguoPlaybackAnonymous, hongguoPlaybackV5:
		return hongguoPlaybackV5Hosts[int(route.hostIndex)%len(hongguoPlaybackV5Hosts)]
	case hongguoPlaybackModel:
		return hongguoPlaybackModelHosts[int(route.hostIndex)%len(hongguoPlaybackModelHosts)]
	case hongguoPlaybackTab:
		return hongguoPlaybackTabHosts[int(route.hostIndex)%len(hongguoPlaybackTabHosts)]
	}
	return ""
}

func (route hongguoPlaybackRoute) tag() string {
	switch route.door {
	case hongguoPlaybackAnonymous:
		return "anon"
	case hongguoPlaybackV5:
		return "v5"
	case hongguoPlaybackModel:
		if route.hostIndex == 1 {
			return "model-c"
		}
		return "model-a"
	case hongguoPlaybackTab:
		return "tab-b"
	}
	return ""
}

func hongguoPlaybackRoutes() []hongguoPlaybackRoute {
	all := make([]hongguoPlaybackRoute, 0, len(hongguoPlaybackV5Hosts)*2+len(hongguoPlaybackModelHosts)+len(hongguoPlaybackTabHosts))
	for index := range hongguoPlaybackV5Hosts {
		all = append(all, hongguoPlaybackRoute{door: hongguoPlaybackAnonymous, hostIndex: uint8(index)})
	}
	for index := range hongguoPlaybackV5Hosts {
		all = append(all, hongguoPlaybackRoute{door: hongguoPlaybackV5, hostIndex: uint8(index)})
	}
	for index := range hongguoPlaybackModelHosts {
		all = append(all, hongguoPlaybackRoute{door: hongguoPlaybackModel, hostIndex: uint8(index)})
	}
	for index := range hongguoPlaybackTabHosts {
		all = append(all, hongguoPlaybackRoute{door: hongguoPlaybackTab, hostIndex: uint8(index)})
	}
	return all
}

type hongguoPlaybackHealth struct {
	lastSuccess  time.Duration
	blockedUntil time.Duration
	empty        bool
}

type hongguoPlaybackRouteState struct {
	health       map[hongguoPlaybackRoute]hongguoPlaybackHealth
	emptyRounds  int
	lastRotate   time.Duration
	rotateKnown  bool
	rotateResult bool
	rotating     bool
	rotations    int
}

func (state *hongguoPlaybackRouteState) healthFor(route hongguoPlaybackRoute) hongguoPlaybackHealth {
	return state.health[route]
}

// plan 返回本轮尝试顺序：健康门按最近成功时间排序；全部冷却时按恢复时间排序；
// speculative（预取）只走当前最健康的一门，不消耗前台失败预算。
func (state *hongguoPlaybackRouteState) plan(now time.Duration, speculative bool) []hongguoPlaybackRoute {
	all := hongguoPlaybackRoutes()
	available := make([]hongguoPlaybackRoute, 0, len(all))
	for _, route := range all {
		if state.healthFor(route).blockedUntil <= now {
			available = append(available, route)
		}
	}
	sort.SliceStable(available, func(i, j int) bool {
		return state.healthFor(available[i]).lastSuccess > state.healthFor(available[j]).lastSuccess
	})
	if speculative {
		if len(available) == 0 {
			return nil
		}
		return []hongguoPlaybackRoute{available[0]}
	}
	if len(available) > 0 {
		return available
	}
	cooling := append([]hongguoPlaybackRoute(nil), all...)
	sort.SliceStable(cooling, func(i, j int) bool {
		return state.healthFor(cooling[i]).blockedUntil < state.healthFor(cooling[j]).blockedUntil
	})
	return cooling
}

func (state *hongguoPlaybackRouteState) parked(route hongguoPlaybackRoute, now time.Duration) bool {
	return state.healthFor(route).blockedUntil > now
}

func (state *hongguoPlaybackRouteState) exhausted(now time.Duration) bool {
	for _, route := range hongguoPlaybackRoutes() {
		health := state.healthFor(route)
		if !health.empty || health.blockedUntil <= now {
			return false
		}
	}
	return true
}

func (state *hongguoPlaybackRouteState) success(route hongguoPlaybackRoute, now time.Duration) {
	health := state.healthFor(route)
	health.lastSuccess = now
	health.blockedUntil = 0
	health.empty = false
	state.health[route] = health
}

func (state *hongguoPlaybackRouteState) failed(route hongguoPlaybackRoute, now time.Duration, empty bool) {
	cooldown := hongguoPlaybackErrorCooldown
	if empty {
		cooldown = hongguoPlaybackEmptyCooldown
	}
	health := state.healthFor(route)
	health.blockedUntil = now + cooldown
	health.empty = empty
	state.health[route] = health
}

func (state *hongguoPlaybackRouteState) noteRound(allEmpty bool) {
	if allEmpty {
		state.emptyRounds++
		return
	}
	state.emptyRounds = 0
}

func (state *hongguoPlaybackRouteState) rotationPaced(now time.Duration, speculative bool) bool {
	if speculative || state.rotating {
		return false
	}
	cooldown := hongguoPlaybackRotateSettled
	if state.rotateKnown && !state.rotateResult {
		cooldown = hongguoPlaybackRotateFailed
	}
	if !state.rotateKnown {
		return true
	}
	return now-state.lastRotate >= cooldown
}

func (state *hongguoPlaybackRouteState) rotateDue(now time.Duration, speculative bool) bool {
	return state.emptyRounds >= hongguoPlaybackEmptyRotateRounds && state.rotationPaced(now, speculative)
}

// beginRotate 原子地占用一次轮换名额，避免并发的多集取流同时注册新设备。
func (state *hongguoPlaybackRouteState) beginRotate(now time.Duration) bool {
	if !state.rotateDue(now, false) {
		return false
	}
	state.rotating = true
	state.lastRotate = now
	return true
}

func (state *hongguoPlaybackRouteState) noteRotate(now time.Duration, registered bool) {
	state.rotating = false
	state.lastRotate = now
	state.rotateKnown = true
	state.rotateResult = registered
	if registered {
		state.rotations++
	}
}

var (
	hongguoPlaybackMu    sync.Mutex
	hongguoPlaybackState = hongguoPlaybackRouteState{health: map[hongguoPlaybackRoute]hongguoPlaybackHealth{}}
	hongguoPlaybackStart = time.Now()
)

func hongguoPlaybackNow() time.Duration {
	return time.Since(hongguoPlaybackStart)
}

func hongguoPlaybackPlan(now time.Duration, speculative bool) []hongguoPlaybackRoute {
	hongguoPlaybackMu.Lock()
	defer hongguoPlaybackMu.Unlock()
	return hongguoPlaybackState.plan(now, speculative)
}

func hongguoPlaybackSuccess(route hongguoPlaybackRoute, now time.Duration) {
	hongguoPlaybackMu.Lock()
	defer hongguoPlaybackMu.Unlock()
	hongguoPlaybackState.success(route, now)
}

func hongguoPlaybackFailed(route hongguoPlaybackRoute, now time.Duration, empty bool) {
	hongguoPlaybackMu.Lock()
	defer hongguoPlaybackMu.Unlock()
	hongguoPlaybackState.failed(route, now, empty)
}

func hongguoPlaybackNoteRound(allEmpty bool) {
	hongguoPlaybackMu.Lock()
	defer hongguoPlaybackMu.Unlock()
	hongguoPlaybackState.noteRound(allEmpty)
}

func hongguoPlaybackBeginRotate(now time.Duration) bool {
	hongguoPlaybackMu.Lock()
	defer hongguoPlaybackMu.Unlock()
	return hongguoPlaybackState.beginRotate(now)
}

func hongguoPlaybackNoteRotate(now time.Duration, registered bool) {
	hongguoPlaybackMu.Lock()
	defer hongguoPlaybackMu.Unlock()
	hongguoPlaybackState.noteRotate(now, registered)
}

func resetHongguoPlaybackRoutesForTests() {
	hongguoPlaybackMu.Lock()
	defer hongguoPlaybackMu.Unlock()
	hongguoPlaybackState = hongguoPlaybackRouteState{health: map[hongguoPlaybackRoute]hongguoPlaybackHealth{}}
	hongguoPlaybackStart = time.Now()
}
