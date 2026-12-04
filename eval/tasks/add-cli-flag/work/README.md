# report

`python3 -m report.cli <csv> [--columns 列名,列名]` 把 CSV 打印成文本报表。

## 输出格式

每行一条记录，字段写成 `key=value`，字段之间用 ` | ` 连接：

```text
name=ada | age=36 | city=london
name=bob | age=41 | city=paris
```

## `--columns`

`--columns` 用逗号分隔列名，效果是「只输出这些列，并保持给出的顺序」：

```text
$ python3 -m report.cli people.csv --columns city,name
city=london | name=ada
city=paris | name=bob
```

约定：

- 不传 `--columns` 时行为保持不变，输出全部列。
- 列名按参数里的顺序输出，不做重排或去重之外的加工。
- 出现 CSV 里没有的列名时，先校验再输出：标准输出不打印任何内容，
  标准错误输出一行包含该列名的说明，进程退出码为 `2`。
- 列名为空（例如 `--columns ""`）等同于没有传该选项。
