package turns

import (
	"context"

	agentturn "github.com/jiawei666/egent/domain/agent/turn"
)

// TurnAcceptor 在一个短事务里提交轮次接受：会话内序号、轮次记录、尚未记录的
// 初始输入与目标续行额度一起写入（ADR 0002）。提交成功后才允许启动执行。
//
// 这是唯一留在应用层的仓储端口：它跨越会话、轮次、消息与目标四个聚合。
type TurnAcceptor interface {
	// TurnStore 是轮次记录的读写端口，终态写入与记录读取归领域方法。
	agentturn.TurnStore
	// AcceptTurn 提交接受，返回分配后的序号、输入与目标额度。
	AcceptTurn(context.Context, agentturn.TurnAcceptance) (agentturn.AcceptedTurn, error)
	// LookupTurnRequest 返回同键请求已经接受的轮次；没有记录时 found 为假。
	LookupTurnRequest(context.Context, agentturn.TurnAcceptance) (agentturn.AcceptedTurn, bool, error)
}
