package agent

// wrapTurn 按逆序组合轮次中间件，使首个中间件位于最外层。
func wrapTurn(middlewares []Middleware, next TurnFunc) TurnFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapTurn(next)
	}
	return next
}

// wrapStep 按逆序组合步骤中间件，使首个中间件位于最外层。
func wrapStep(middlewares []Middleware, next StepFunc) StepFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapStep(next)
	}
	return next
}

// wrapModel 按逆序组合模型中间件，使首个中间件位于最外层。
func wrapModel(middlewares []Middleware, next ModelFunc) ModelFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapModel(next)
	}
	return next
}

// wrapTool 按逆序组合工具中间件，使首个中间件位于最外层。
func wrapTool(middlewares []Middleware, next ToolFunc) ToolFunc {
	for index := len(middlewares) - 1; index >= 0; index-- {
		next = middlewares[index].WrapTool(next)
	}
	return next
}
