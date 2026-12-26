package tui

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/lipgloss"
)

const (
	// scrambleFrameCount 是乱码动画预渲染的帧数，播放到末尾后循环。
	scrambleFrameCount = 10
	// scrambleFPS 是乱码动画的刷新间隔，比原来的转圈快一倍。
	scrambleFPS = 50 * time.Millisecond
	// scrambleEllipsisSteps 是省略号每一档停留的帧数。
	scrambleEllipsisSteps = 8
	// scrambleEllipsisWidth 是省略号补齐后的固定宽度。
	//
	// 省略号帧本身宽度在 0 到 3 之间变化，补齐后状态词后面的耗时才不会
	// 每 400 毫秒左右左右抖动一次。
	scrambleEllipsisWidth = 3
	// scrambleMaxColumns 是思考中乱码区展开到的最大列数。
	scrambleMaxColumns = 18
	// scrambleIdleColumns 是不在思考时保留的列数。
	//
	// 工具执行期间不产生思考内容，但轮次仍在运行，留几列让状态行不空着。
	scrambleIdleColumns = 8
	// scrambleBirthInterval 是相邻两列开始跳动的间隔帧数。
	//
	// 新列先显示一个同色下划线占位，之后隔几帧再开始跳字；落位顺序是随机的，
	// 所以看到的是乱码零星落在下划线上、再逐渐填满，而不是从左往右铺开。
	scrambleBirthInterval = 2
	// scrambleBirthGlyph 是还没开始跳动时显示的占位字形。
	scrambleBirthGlyph = "_"
)

// scrambleGlyphs 是乱码动画使用的字形集合。
//
// 不含下划线：下划线是入场占位，混进随机字形就分不清「还没落位」和
// 「已经跳到 _」了。
var scrambleGlyphs = []rune("0123456789abcdefABCDEF~!@#$£€%^&*()+=")

// scrambleEllipsis 是状态词末尾循环播放的省略号。
var scrambleEllipsis = []string{"", ".", "..", "..."}

// scrambleClock 是运行状态动画的心跳。
//
// 它只负责按固定间隔推进帧序号，字形和配色由界面按当前主题自行渲染，
// 所以帧内容本身不使用。
var scrambleClock = spinner.Spinner{
	Frames: make([]string, scrambleFrameCount),
	FPS:    scrambleFPS,
}

// scrambleAnimation 保存某一组设置下预渲染好的乱码帧。
type scrambleAnimation struct {
	// frames 是循环播放的帧，每帧按列保存已经着色的字形。
	frames [][]string
	// birth 是按列预渲染的入场占位下划线，颜色与该列乱码一致。
	birth []string
}

// scrambleAnimations 缓存预渲染结果，键包含渐变色和色彩档位。
//
// 每次心跳都会重绘状态行，逐帧重新着色会让终端渲染变成瓶颈；缓存同时
// 保证同一组设置下字形序列稳定，便于测试和截图比对。
var scrambleAnimations = struct {
	// mu 保护 cache 的并发读写。
	mu sync.Mutex
	// cache 保存已经生成的乱码帧。
	cache map[string]*scrambleAnimation
}{cache: make(map[string]*scrambleAnimation)}

// scrambleTargetColumns 返回思考中应该展开到的列数。
//
// 窄屏优先保住状态词和耗时，乱码区随之收缩，避免整行被截断。
func scrambleTargetColumns(width int) int {
	switch {
	case width < 24:
		return 6
	case width < 48:
		return 10
	default:
		return scrambleMaxColumns
	}
}

// scrambleIdleColumnsFor 返回不在思考时保留的列数，不超过目标列数。
func scrambleIdleColumnsFor(width int) int {
	return min(scrambleIdleColumns, scrambleTargetColumns(width))
}

// scrambleAnimationFor 返回指定渐变的乱码帧，首次使用时生成并缓存。
func scrambleAnimationFor(from string, to string) *scrambleAnimation {
	key := fmt.Sprintf(
		"%s|%s|%d",
		from,
		to,
		lipgloss.ColorProfile(),
	)
	scrambleAnimations.mu.Lock()
	defer scrambleAnimations.mu.Unlock()
	if cached, ok := scrambleAnimations.cache[key]; ok {
		return cached
	}
	animation := newScrambleAnimation(from, to)
	scrambleAnimations.cache[key] = animation
	return animation
}

// newScrambleAnimation 按最大列数生成一整套乱码帧。
//
// 帧固定按 scrambleMaxColumns 生成，宽度变化时只截取前缀：这样第 i 列的
// 字形和颜色不随宽度变化，收缩时观感是右边少掉几列，而不是整行重新洗牌。
// 随机数种子只取决于列数上界，同一组设置每次都生成相同的字形序列，避免
// 每次重启终端时动画看起来完全不同。
func newScrambleAnimation(from string, to string) *scrambleAnimation {
	ramp := gradientRamp(from, to, scrambleMaxColumns)
	birth := make([]string, scrambleMaxColumns)
	for column := range birth {
		birth[column] = lipgloss.NewStyle().
			Foreground(lipgloss.Color(ramp[column])).
			Render(scrambleBirthGlyph)
	}
	rng := rand.New(rand.NewPCG(uint64(scrambleMaxColumns), 0x5ca1ab1e))
	frames := make([][]string, scrambleFrameCount)
	for index := range frames {
		cells := make([]string, scrambleMaxColumns)
		for column := range cells {
			glyph := scrambleGlyphs[rng.IntN(len(scrambleGlyphs))]
			cells[column] = lipgloss.NewStyle().
				Foreground(lipgloss.Color(ramp[column])).
				Render(string(glyph))
		}
		frames[index] = cells
	}
	return &scrambleAnimation{frames: frames, birth: birth}
}

// gradientRamp 在两种颜色之间生成 steps 个等距色值。
func gradientRamp(from string, to string, steps int) []string {
	if steps <= 0 {
		return nil
	}
	ramp := make([]string, steps)
	if steps == 1 {
		ramp[0] = from
		return ramp
	}
	for index := range ramp {
		alpha := float64(index) / float64(steps-1)
		ramp[index] = blendHex(from, to, alpha)
	}
	return ramp
}

// scrambleBirthOrder 返回当前宽度下各列的落位次序：order[column] 是该列
// 排第几落位，取值 0..columns-1。
//
// 种子取步骤起始帧，所以每个步骤的落位顺序都不同、步骤内又保持稳定；
// 按每帧重新洗牌会让已经亮起来的格子又变回下划线。次序在最大列数上洗一次，
// 再按当前宽度取相对名次，宽度变化时已亮格子不会跳位置。
func scrambleBirthOrder(stepStart int, columns int) []int {
	slots := make([]int, scrambleMaxColumns)
	for index := range slots {
		slots[index] = index
	}
	rng := rand.New(rand.NewPCG(uint64(stepStart)+1, 0x9e3779b9))
	rng.Shuffle(len(slots), func(i int, j int) {
		slots[i], slots[j] = slots[j], slots[i]
	})
	columns = min(max(0, columns), scrambleMaxColumns)
	order := make([]int, columns)
	for column := range order {
		rank := 0
		for other := 0; other < columns; other++ {
			if slots[other] < slots[column] {
				rank++
			}
		}
		order[column] = rank
	}
	return order
}

// scrambleStatus 渲染乱码动画、状态词和循环省略号。
//
// 状态词为空时只输出乱码，供「运行中」这种由耗时代替文案的场景使用。
//
// columns 是当前动画宽度，随思考起落逐列增减；lit 是其中已经亮起的列数，
// 其余列显示同色下划线占位。落位顺序由 stepStart 洗牌得到：入场和回落都是
// 按这个顺序一格一格出现或退回。
//
// 乱码区从主题主色渐变到副色，状态词和省略号保持弱化样式，避免整行
// 变成彩色；step 为负或超过帧数时按循环取值。
func (t theme) scrambleStatus(
	label string,
	step int,
	columns int,
	lit int,
	stepStart int,
) string {
	// 宽度不超过预渲染的列数上界，否则没有对应的字形可用。
	columns = min(max(0, columns), scrambleMaxColumns)
	var builder strings.Builder
	if columns > 0 {
		animation := scrambleAnimationFor(
			t.colors.primary,
			t.colors.secondary,
		)
		frame := animation.frames[((step%len(animation.frames))+
			len(animation.frames))%len(animation.frames)]
		// 步骤起始帧决定这一轮的落位顺序：同一步骤内固定，不同步骤各自洗牌。
		order := scrambleBirthOrder(stepStart, columns)
		for column := range columns {
			if order[column] >= lit {
				builder.WriteString(animation.birth[column])
				continue
			}
			builder.WriteString(frame[column])
		}
		builder.WriteString(" ")
	}
	// label 为空时只画乱码和后面的耗时，不再补状态词和省略号。
	if label == "" {
		return strings.TrimRight(builder.String(), " ")
	}
	builder.WriteString(t.faint.Bold(true).Render(label))

	ellipsis := scrambleEllipsis[((step/scrambleEllipsisSteps)%len(scrambleEllipsis)+len(scrambleEllipsis))%
		len(scrambleEllipsis)]
	builder.WriteString(t.faint.Render(ellipsis))
	if padding := scrambleEllipsisWidth - len(ellipsis); padding > 0 {
		builder.WriteString(strings.Repeat(" ", padding))
	}
	return builder.String()
}
