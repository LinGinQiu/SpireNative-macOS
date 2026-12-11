// Loopback-only native advice for Standard solo.
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const capBytes = 262144
const modelFloorsScale = 50
const maxGames = 32

type obj = map[string]any
type req struct {
	Op        string `json:"op"`
	Client    string `json:"client"`
	Game      string `json:"game"`
	ID        int64  `json:"id"`
	Flags     *int   `json:"reset_flags"`
	Mode      string `json:"game_mode"`
	Peek      *bool  `json:"peek"`
	Model     string `json:"model"`
	Character string `json:"character"`
	PrevRow   *int   `json:"prev_action"`
	PrevStep  *int   `json:"prev_step_id"`
}
type action struct {
	Row   int     `json:"row"`
	Logit float64 `json:"logit"`
	Prob  float64 `json:"prob"`
}
type score struct {
	Value      float64  `json:"value"`
	Pwin       float64  `json:"pwin"`
	Floors     float64  `json:"floors_pred"`
	HP         float64  `json:"hp_pred"`
	EncodeMS   float64  `json:"encode_ms"`
	InferMS    float64  `json:"infer_ms"`
	TokenSlots int      `json:"token_slots"`
	Features   string   `json:"state_features"`
	Actions    []action `json:"actions"`
}
type decision struct {
	room      roomKey
	step      int32
	frame     observation
	digest    [32]byte
	menu      bool
	key       stateKey
	architect map[int]bool
	nActions  int
	banned    []int
	reply     obj
}
type gameState struct {
	character int
	used      uint64
	last      *decision
	cycle     cycleState
	shop      shopGuard
	reward    rewardState
}
type pilot struct {
	engine, graph string
	worker        *nativeWorker
	roster        []role
	active        *role
	selected      *role // nil means automatic matching to the acting character.
	rules         *menuRules
	guard         *guardRules
	mu            sync.Mutex
	games         map[string]gameState
	tick          uint64
}

func u(b []byte, i int) uint32 { return binary.LittleEndian.Uint32(b[i : i+4]) }
func receive(s io.Reader) (r req, b []byte, e error) {
	var p [4]byte
	if _, e = io.ReadFull(s, p[:]); e != nil {
		return
	}
	n := u(p[:], 0)
	if n < 4 || n > capBytes+65540 {
		return r, nil, errors.New("message length")
	}
	all := make([]byte, n)
	if _, e = io.ReadFull(s, all); e != nil {
		return
	}
	j := u(all, 0)
	if j == 0 || j > n-4 || j > 65536 {
		return r, nil, errors.New("request header length")
	}
	e = json.Unmarshal(all[4:4+j], &r)
	return r, all[4+j:], e
}
func send(s io.Writer, o obj) error {
	b, e := json.Marshal(o)
	if e != nil {
		return e
	}
	message := make([]byte, 4+len(b))
	binary.LittleEndian.PutUint32(message, uint32(len(b)))
	copy(message[4:], b)
	_, e = s.Write(message)
	return e
}
func fp(b []byte) [32]byte {
	// Host processing time is excluded from the retry key.
	c := append([]byte{}, b...)
	clear(c[56:60])
	return sha256.Sum256(c)
}

func (p *pilot) remember(game string, state gameState) {
	if _, existing := p.games[game]; !existing && len(p.games) >= maxGames {
		oldest := game
		used := p.tick
		for key, other := range p.games {
			if other.used < used {
				oldest, used = key, other.used
			}
		}
		delete(p.games, oldest)
	}
	p.tick++
	state.used = p.tick
	p.games[game] = state
}

func (p *pilot) infer(r req, b []byte) (obj, error) {
	if len(r.Game) == 0 || len(r.Game) > 256 || (r.Mode != "" && !strings.EqualFold(r.Mode, "standard")) {
		return nil, errors.New("目前支持标准模式单人游戏")
	}
	obs, e := readObservation(b)
	if e != nil {
		return nil, e
	}
	frameRole := p.roleForID(obs.tables[tableSeats].at(0, seatCharacter))
	if frameRole == nil {
		return nil, errors.New("当前角色的原生模型不可用")
	}
	if obs.menu() && p.rules == nil {
		return nil, errors.New("当前是战斗外场景，需要加载官方规则数据")
	}
	peek := r.Peek != nil && *r.Peek
	d := fp(b)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.selected != nil && p.selected != frameRole {
		reply := p.modelMeta(p.selected)
		reply["ok"] = false
		reply["error"] = "手动选择的模型与当前角色不同，请选择自动匹配或切换模型"
		reply["frame_character"] = frameRole.character
		reply["character_mismatch"] = true
		return reply, nil
	}
	if (r.Flags != nil && *r.Flags != frameRole.flags) || !frameRole.acceptsTables(int(u(b, 32))) {
		reply := p.modelMeta(frameRole)
		reply["ok"] = false
		reply["error"] = "reset_flags_mismatch"
		reply["frame_character"] = frameRole.character
		return reply, nil
	}
	if err := p.activate(frameRole); err != nil {
		return nil, err
	}
	game := p.games[r.Game]
	if game.character != frameRole.id {
		game = gameState{character: frameRole.id}
	}
	last := game.last
	sameStep := last != nil && last.room.episode == obs.room.episode && obs.step == last.step
	if last != nil && !peek {
		if last.digest == d {
			p.remember(r.Game, game)
			return last.reply, nil
		}
		if last.room.episode == obs.room.episode && obs.step < last.step {
			return nil, errors.New("收到早于当前决策的战斗观测")
		}
	}

	// A rejected or speculative frame must leave the committed decision intact.
	x, e := p.scoreFrame(b, obs.actions)
	if e != nil {
		return nil, e
	}
	key := stateKey{}
	if obs.menu() {
		features, err := hex.DecodeString(x.Features)
		if err != nil || len(features) < 16 {
			return nil, errors.New("原生后端缺少场景状态")
		}
		key = sha256.Sum256(features)
	}

	state := game.cycle.clone()
	trackersReset := false
	stepMatch := last != nil && r.PrevRow != nil && *r.PrevRow >= 0 && *r.PrevRow < last.nActions &&
		(r.PrevStep == nil || *r.PrevStep == int(last.step))
	if last != nil && !peek && !sameStep {
		if stepMatch && !slices.Contains(last.banned, *r.PrevRow) {
			state.record(last, *r.PrevRow)
		} else {
			state = cycleState{}
			trackersReset = true
		}
	}
	mask := state.observe(obs, key, p.rules, frameRole)
	var push guardDecision
	shop := game.shop.clone()
	reward := game.reward.clone()
	if p.guard != nil {
		if last != nil && (last.room.episode != obs.room.episode || last.room.floor != obs.room.floor) {
			shop = shopGuard{}
			reward = rewardState{}
		} else if stepMatch && !peek && !sameStep {
			p.guard.recordShop(&shop, last.frame, *r.PrevRow)
			reward.record(last.frame, *r.PrevRow, p.rules)
		}
		shop.sync(obs)
		push = p.guard.evaluate(obs, x, mask.rows, p.rules, shop, &reward, p.scoreFrame)
	}
	reply := advice(x, obs, mask, push, p.guard != nil, frameRole)
	reply["trackers_reset"] = trackersReset
	if !peek {
		var architect map[int]bool
		if obs.menu() && obs.global(globalKind) == kindEvent {
			architect = make(map[int]bool)
			for i := range obs.actions {
				if p.rules.advancesArchitect(obs, i) {
					architect[i] = true
				}
			}
		}
		last = &decision{room: obs.room, step: obs.step, frame: obs, digest: d, menu: obs.menu(), key: key,
			architect: architect, nActions: obs.actions, banned: mask.rows, reply: reply}
		p.remember(r.Game, gameState{character: frameRole.id, last: last, cycle: state, shop: shop, reward: reward})
	}
	return reply, nil
}

func (p *pilot) activate(r *role) error {
	if p.worker != nil && p.active == r {
		return nil
	}
	worker, err := startNativeWorker(p.engine, p.graphFor(r), r.id)
	if err != nil {
		fmt.Fprintln(os.Stderr, "原生后端启动失败：", r.character, err)
		return errors.New("角色模型启动失败，请查看终端")
	}
	p.stopWorker()
	p.active, p.worker = r, worker
	return nil
}

func (p *pilot) stopWorker() {
	if p.worker != nil {
		p.worker.stop()
		p.worker = nil
	}
}

func (p *pilot) scoreFrame(b []byte, n int) (*score, error) {
	var reply workerMessage
	for attempt := range 2 {
		if err := p.activate(p.active); err != nil {
			return nil, err
		}
		var err error
		reply, err = p.worker.exchange(b, 12*time.Second)
		if err == nil {
			break
		}
		p.stopWorker()
		if errors.Is(err, errWorkerTimeout) {
			return nil, err
		}
		if attempt == 1 {
			fmt.Fprintln(os.Stderr, "原生后端通信失败：", err)
			return nil, errors.New("原生后端通信失败，请查看终端")
		}
	}
	if reply.Rejected {
		return nil, errors.New("当前观测无法评分，请查看终端")
	}
	x := reply.score
	if len(x.Actions) != n || x.Pwin < 0 || x.Pwin > 1 {
		return nil, errors.New("原生结果校验失败")
	}
	seen := make([]bool, n)
	sum := 0.0
	last := math.Inf(1)
	for _, a := range x.Actions {
		if a.Row < 0 || a.Row >= n || seen[a.Row] || a.Prob < 0 || a.Prob > 1 || a.Logit > last {
			return nil, errors.New("原生动作行校验失败")
		}
		seen[a.Row] = true
		sum += a.Prob
		last = a.Logit
	}
	if math.Abs(sum-1) > 1e-5 {
		return nil, errors.New("原生概率校验失败")
	}
	return &x, nil
}

func (p *pilot) warmStart() error {
	if err := p.activate(p.active); err != nil {
		return err
	}
	fixture, err := os.ReadFile(filepath.Join(filepath.Dir(p.graph), "selftest.obs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	obs, err := readObservation(fixture)
	if err != nil {
		return err
	}
	_, err = p.scoreFrame(fixture, obs.actions)
	return err
}

func advice(raw *score, obs observation, mask cycleStatus, push guardDecision, guardOn bool, r *role) obj {
	legal := make([]action, 0, obs.actions)
	var banned []action
	for _, row := range raw.Actions {
		if slices.Contains(mask.rows, row.Row) || slices.Contains(push.rows, row.Row) {
			banned = append(banned, row)
		} else {
			legal = append(legal, row)
		}
	}
	best := legal[0].Logit
	sum := 0.0
	for _, row := range legal {
		sum += math.Exp(row.Logit - best)
	}
	rows := make([]obj, 0, len(raw.Actions))
	entropy := 0.0
	for _, row := range legal {
		delta := row.Logit - best
		logProb := delta - math.Log(sum)
		prob := math.Exp(logProb)
		entropy -= prob * logProb
		rows = append(rows, obj{"row": row.Row, "logit": row.Logit, "prob": prob, "delta_logit": delta, "banned": false})
	}
	for _, row := range banned {
		rows = append(rows, obj{"row": row.Row, "logit": row.Logit, "prob": 0.0, "delta_logit": row.Logit - best, "banned": true})
	}
	normalized := 0.0
	if len(legal) > 1 {
		normalized = entropy / math.Log(float64(len(legal)))
	}
	if push.event == "poison_lethal" {
		chosen := slices.IndexFunc(legal, func(a action) bool { return a.Row == push.chosen })
		reference := legal[chosen].Logit
		for i, r := range rows {
			z := r["logit"].(float64)
			r["prob"], r["delta_logit"] = 0.0, z-reference
			if i == chosen {
				r["prob"] = 1.0
			}
		}
		if chosen > 0 {
			picked := rows[chosen]
			copy(rows[1:chosen+1], rows[:chosen])
			rows[0] = picked
		}
		entropy, normalized = 0, 0
	}
	var hp any
	if obs.global(globalInCombat) != 0 {
		hp = raw.HP
	}
	var event, reason, original any
	if push.event != "" {
		event, original = push.event, push.original
	}
	if push.reason != "" {
		reason = push.reason
	}
	return obj{"ok": true, "n_actions": len(rows), "actions": rows,
		"pwin": raw.Pwin, "value": raw.Value, "floors_pred": raw.Floors * modelFloorsScale, "hp_pred": hp,
		"encode_ms": raw.EncodeMS, "infer_ms": raw.InferMS, "token_slots": raw.TokenSlots,
		"entropy": entropy, "entropy_norm": normalized, "model": r.label(), "model_file": r.label(),
		"model_character": r.character, "frame_character": r.character, "model_is_dread": false,
		"frame_is_dread": false, "character_mismatch": false, "reset_flags": r.flags, "ux_guard_enabled": guardOn,
		"ux_guard_event": event, "ux_guard_reason": reason, "ux_guard_orig_row": original,
		"status": obj{"cycle_banned": mask.banned, "banned_rows": append([]int{}, mask.rows...),
			"removal_rule": mask.removal, "rule_row": mask.ruleRow, "ux_guard_banned_rows": append([]int{}, push.rows...),
			"ux_guard_event": event, "ux_guard_reason": reason},
	}
}

func (p *pilot) modelMeta(r *role) obj {
	mode, selection := "auto", "auto"
	if p.selected != nil {
		mode, selection = "manual", p.selected.character
	}
	return obj{"ok": true, "server": "advisor/1", "server_version": "1.9.0",
		"reset_flags": r.flags, "model_character": r.character, "model_is_dread": false, "model_file": r.label(),
		"selection_mode": mode, "selected_model": selection,
		"auto_switch_models": p.selected == nil, "ux_guard_enabled": p.guard != nil, "model": r.summary(p.rules != nil)}
}

func (p *pilot) meta() obj {
	reply := p.modelMeta(p.active)
	available := make([]obj, 0, len(p.roster))
	for i := range p.roster {
		r := &p.roster[i]
		entry := r.summary(p.rules != nil)
		entry["active"] = r == p.active
		available = append(available, entry)
	}
	reply["available_models"] = available
	return reply
}

func (p *pilot) selectModel(r req) (obj, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if r.Mode != "" && !strings.EqualFold(r.Mode, "standard") {
		return nil, errors.New("目前支持标准模式单人游戏")
	}
	target := p.active
	var selection *role
	if name := strings.TrimSpace(r.Model); name == "" || strings.EqualFold(name, "auto") {
		if current := p.roleForName(r.Character); current != nil {
			target = current
		}
		if len(p.roster) == 1 {
			selection = target
		}
	} else {
		selection = p.roleForName(name)
		if selection == nil {
			return nil, errors.New("找不到指定的原生模型")
		}
		target = selection
	}
	if err := p.activate(target); err != nil {
		return nil, err
	}
	p.selected = selection
	return p.meta(), nil
}
func (p *pilot) serve(c net.Conn) {
	defer c.Close()
	rd := bufio.NewReader(c)
	hello := false
	for {
		r, b, e := receive(rd)
		if e != nil {
			return
		}
		o := obj{"ok": false, "id": r.ID, "error": "当前原生服务不支持此请求"}
		if r.Op == "hello" && len(b) == 0 {
			hello = true
			p.mu.Lock()
			o = p.meta()
			p.mu.Unlock()
			fmt.Println("SpireAdvisor 已连接")
		}
		if !hello {
			return
		}
		switch r.Op {
		case "list_models", "reset":
			if len(b) == 0 {
				p.mu.Lock()
				if r.Op == "reset" {
					delete(p.games, r.Game)
				}
				o = p.meta()
				p.mu.Unlock()
				o["id"], o["op"] = r.ID, r.Op
			}
		case "select_model":
			if len(b) == 0 {
				x, err := p.selectModel(r)
				if err != nil {
					o["error"] = err.Error()
					break
				}
				o = x
				o["id"], o["op"] = r.ID, r.Op
			}
		case "infer":
			x, e := p.infer(r, b)
			if e != nil {
				o["error"] = e.Error()
				break
			}
			o = maps.Clone(x)
			o["id"] = r.ID
		}
		_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if send(c, o) != nil {
			return
		}
	}
}
func main() {
	// Windows launchers attach the service to their job before it spawns a worker.
	if runtime.GOOS == "windows" && os.Getenv("SPIRENATIVE_WAIT_FOR_LAUNCHER") == "1" {
		var start [1]byte
		if _, err := io.ReadFull(os.Stdin, start[:]); err != nil || start[0] != 1 {
			return
		}
	}
	if len(os.Args) < 3 || len(os.Args) > 5 {
		fmt.Fprintln(os.Stderr, "usage: game_pilot ENGINE MODEL|--all-characters [PORT [VOCAB_DIR]]")
		os.Exit(2)
	}
	port := 47800
	if len(os.Args) >= 4 {
		var e error
		port, e = strconv.Atoi(os.Args[3])
		if e != nil || port < 0 || port > 65535 {
			fmt.Fprintln(os.Stderr, "无效的本地监听端口")
			os.Exit(2)
		}
	}
	engine, e := filepath.Abs(os.Args[1])
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	roster := roles[:1]
	modelPath := os.Args[2]
	if modelPath == "--all-characters" {
		roster = roles[:]
		modelPath = filepath.Join(filepath.Dir(engine), roster[0].graphName())
	}
	graph, e := filepath.Abs(modelPath)
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	if s, e := os.Stat(engine); e != nil || !s.Mode().IsRegular() {
		fmt.Fprintln(os.Stderr, "文件不可读：", engine)
		os.Exit(1)
	}
	var rules *menuRules
	vocab := filepath.Join(filepath.Dir(graph), "vocab")
	if len(os.Args) == 5 {
		vocab = os.Args[4]
	}
	if _, e := os.Stat(vocab); e == nil || len(os.Args) == 5 || len(roster) > 1 || !os.IsNotExist(e) {
		rules, e = loadMenuRules(vocab)
		if e != nil {
			fmt.Fprintln(os.Stderr, "官方规则数据无法加载：", e)
			os.Exit(1)
		}
	}
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if e != nil {
		fmt.Fprintf(os.Stderr, "无法监听本地端口 %d：%v\n", port, e)
		os.Exit(1)
	}
	defer l.Close()
	// The Workshop mod owns the write end of stdin. EOF also covers a game crash.
	if os.Getenv("SPIRENATIVE_STOP_ON_STDIN_EOF") == "1" {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			_ = l.Close()
		}()
	}
	var guard *guardRules
	if rules != nil && os.Getenv("SPIRENATIVE_UX_GUARD") != "0" {
		guard = newGuardRules(rules.vocab)
	}
	p := pilot{engine: engine, graph: graph, roster: roster, active: &roster[0],
		rules: rules, guard: guard, games: make(map[string]gameState)}
	if len(roster) == 1 {
		p.selected = p.active
	}
	if err := verifyGraphs(&p); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := p.warmStart(); err != nil {
		p.stopWorker()
		fmt.Fprintln(os.Stderr, "原生模型初始化失败：", err)
		os.Exit(1)
	}
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.stopWorker()
	}()
	fmt.Printf("等待 SpireAdvisor 连接 %s。模型数量 %d。\n", l.Addr(), len(p.roster))
	for {
		c, e := l.AcceptTCP()
		if e != nil {
			if !errors.Is(e, net.ErrClosed) {
				fmt.Println("预览结束：", e)
			}
			return
		}
		go p.serve(c)
	}
}
