// Package sqlite 提供会话、轮次、消息、压缩检查点、目标和清单的 SQLite 仓储。
//
// 每个实体一个文件，行映射与读写方法挂在对应的结构体上；所有仓储平铺在同一目录，
// 不按表再拆子目录，也不把各表方法集中到一个全局 Store。表结构由
// migrations/ 中的 Goose SQL 迁移维护，仓储内不建表。
package sqlite
