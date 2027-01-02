# Python 代码质量助手

可以直接从命令行生成中文重构清单，也可用 iCode 插件结合源码追问。命令行分析和报告对比不需要模型。以下命令从本仓库根目录运行，示例适用于 macOS 和 Linux。

## 查看最值得先改的函数

使用 Python 3.11 或更新版本。已安装兼容 schema 2 的 pyscn 时可以跳过构建。若使用源码构建，需要 Go 1.26 和 C 工具链。

```sh
make build build-mcp
export PATH="$PWD:$PATH"
python3 quality_agent/review.py quality_agent --top 3
```

将 `quality_agent` 参数换成要评审的 Python 项目目录。每条建议标出路径、行号、函数名、圈复杂度、认知复杂度和嵌套深度。助手按 pyscn 的高、中风险等级排序，同级按这三项指标降序排列。建议来自指标规则，需结合源码复核。

目录评审会显式指定 `--min-complexity 1`，保留项目的文件排除规则和风险阈值。若项目设置了 `report_unchanged = false` 且汇总显示确实缺行，助手会追加 `--report-unchanged` 重扫一次。直接运行 `pyscn analyze` 且省略开关时，仍沿用项目配置。

## 只看与基线的差异

在改代码前保存基线，改完后在同一路径、同一版本和配置下再扫一次。以下示例使用本仓库构建的 pyscn。旧版若不支持 `--report-unchanged`，请确认项目的 `report_unchanged` 为 `true`，并在保存基线时省略该开关。

```sh
reports=$(mktemp -d)
(cd quality_agent && pyscn analyze --select complexity --min-complexity 1 --report-unchanged --json --output - .) > "$reports/before.json"
# 完成待评审的代码改动后再执行下面一行
python3 quality_agent/review.py quality_agent --baseline "$reports/before.json" --top 5
```

已有两份 JSON 时无需安装 pyscn。

比较时会核对两份报告都记录的风险阈值，范围包括 `low_threshold`、`medium_threshold`、`cognitive_complexity_threshold` 和 `nesting_depth_threshold`。例如，圈复杂度从 19 升到 20 时，若同时把中风险上限从 19 改成 22，同一个函数的评级可能从高风险变为中风险。助手会列出阈值差异并返回 2。若项目确实更新了标准，请用新阈值重新扫描两个版本。

如果两份报告都记录了 `recursive`，助手也会核对递归设置。设置不同时返回 2，请使用一致的设置重新扫描两个版本。助手不会根据函数记录的增删推断扫描范围变化。

助手从 `complexity.config` 和 `complexity.request` 读取上述设置。出现非法值或同一报告的两处记录不一致时也会返回 2。旧报告缺少的设置不参与核对。

比较前请确认两次扫描采用相同的计数规则。两种规则分别核对，各自的版本是正整数，与软件版本和报告格式版本无关。

- `complexity.cyclomatic_revision` 标记圈复杂度计数规则。例如，推导式中的 `if a if b` 应计为两次判断，早期版本可能只计最后一次。
- `complexity.nesting_revision` 标记嵌套深度计数规则。例如，`return [sum(v for v in row) for row in rows]` 中，列表推导式包含生成器表达式，嵌套深度为 2。旧扫描器可能报告 0。即使圈复杂度完全相同，两次扫描也可能得出不同的风险等级。

只要有一种规则的版本不同，或仅一份报告记录了该版本，评审就返回 2。请用同一版本的扫描器重新扫描两份代码。如果两份报告都缺少某种标记，仍可比较，但助手无法核对这一项。单独读取旧报告不受影响。

本分支处理循环 `else` 后，含已分析作用域的报告会写入 `cyclomatic_revision=7`。即使所有函数都被展示阈值过滤，也会保留这个标记。编号只用于判断规则是否相同。其他分支的编号可能对应不同的独立改动。

旧报告中，循环 `else` 里的条件可能未计入圈复杂度。即使源码没变，新旧报告也可能给出不同分数。若评审提示 `cyclomatic_revision 未标记 → 7`，请用同一份新版二进制分别扫描基线提交与当前提交，然后重新比较。两份均未标记的存量报告仍能读取和比较，无法据此确认规则相同。

新版扫描器在 `complexity.file_selection_fingerprint` 中记录生效的文件包含和排除规则摘要。两份报告都提供该字段时，若摘要不同，助手会停止比较并返回 2。即使两套规则目前选中了相同文件，也请先统一规则再重新扫描。旧报告缺少此项时，可与使用常规筛选规则的 `v1:` 报告比较，但无法核对筛选规则。

当扫描器显式选取默认跳过的 `build`、`dist`、`venv` 或 `env` 源码目录时，摘要前缀为 `v2:`。例如，在 `[analysis]` 下设置 `include_patterns = ["**/*.py", "pkg/engine/build/builder.py"]` 可单独加入该源文件。早期版本即使配置完全相同也可能跳过这个目录。因此，只要任一侧使用 `v2:`，另一侧也须有相同的完整摘要。

当两份报告都含有 `complexity.scan_inputs` 时，助手还会核对筛选根的位置和显式传给扫描器的目录、文件入口。把整个目录换成其中一个文件、少传一个入口或改变筛选根时，助手会停止比较并返回 2。扫描同一目录时，正常删除其中的文件不影响入口。若一份旧报告没有清单，助手仍允许比较，需要自行核对入口。清单格式错误或版本未知时，即使只读一份报告也会返回 2。

版本 1 使用小写 SHA-256 摘要。路径以斜杠分隔并按 UTF-8 编码。`anchor` 记录筛选根相对于所有入口和筛选根最近公共目录的位置。`directories` 和 `files` 分别记录相对于筛选根的显式目录和文件，摘要各自排序并去重。请确认两次扫描针对同一逻辑项目。两个子项目即使各有项目标记，相对各自根目录的入口也可能同为 `.`。如果只能从入口推断根目录、显式文件位于筛选根之外或使用自定义文件读取器，扫描器可能省略这份清单。此时请自行核对扫描范围。

改名的显式文件可通过 `--rename` 同步对应，其他入口仍须一致。在项目外调用时，`file_aliases` 可将报告中清理后的文件路径摘要直接对应到 `files` 里的入口摘要。只查一次对应关系，不按路径后缀推断，也不把目录内函数的位置当成显式入口。如果文件已有路径别名，请按报告中的别名传入改名前后的路径。仅与别名目标同名的目录内文件无法证明入口改名。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json
```

助手会核对当前报告和基线报告中的函数总数与明细条数。总数包括模块记录，类作用域另计。若过滤导致明细缺失，助手会以退出码 2 停止评审，避免漏报或把已有函数标成“基线未见”。请用 `--min-complexity 1` 和 `[complexity]` 下的 `report_unchanged = true` 重新生成完整报告。没有提供汇总计数的报告默认仍可读取，但无法核对条数。

如果 CI 传输报告时可能丢失汇总，可在评审命令上加 `--require-counts`。当前报告和基线各自都要在 `summary` 或 `complexity.summary` 中提供 `total_functions` 或 `functions_parsed`。明示的零条记录有效。任一侧缺失计数时，助手会指出是哪份报告，返回 2 且不输出通过结果。该选项只核对明细条数，无法证明扫描覆盖了每个预期文件。

```sh
python3 quality_agent/review.py --baseline before.json --report after.json --require-counts --fail-on high --json
```

只列出当前为中高风险、且基线未见或任一指标上升的函数。按相对路径、函数限定名和同名函数在文件中的顺序匹配。改名、移动文件或调整同名定义顺序可能改变匹配结果。“基线未见”不代表一定是新代码。分析失败、存在解析诊断或报告不完整时退出码为 2。成功生成报告时为 0，即使列出了建议。

## 文件改名后继续比较

例如，把 `src/old.py` 移到 `src/new.py` 后，只要函数的限定名保持不变，就可以把旧指标带到新路径。使用两份现成报告时运行以下命令。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --rename src/old.py src/new.py
```

也可以用目录替换 `--report after.json`，并为其他文件重复传入 `--rename 旧路径 新路径`。使用报告中的相对路径。在 Git 工作区中可先用 `git diff --name-status --find-renames --diff-filter=R BASE HEAD` 核对文件路径。[Git 的改名检测](https://git-scm.com/docs/git-diff)依据相似度推断，工具只采用显式传入的映射。

仅改路径、指标不变的函数会从增量清单消失。若指标上升，清单会同时展示原位置、新位置和变化值。每条路径在对应报告中都必须有函数记录，映射必须一一对应。交换路径时需同时提供两个方向。遇到目标冲突或缺少文件记录时，工具会拒绝比较并指出问题。函数改名或同名定义顺序改变仍需人工确认。

## 让 CI 按增量风险决定是否通过

以下命令把评审结果写入 JSON 文件。若本次出现基线未见的高风险函数，或现有函数任一指标上升且当前为高风险，命令会返回 1。原本就存在且没有变差的高风险函数不会阻止通过。

```sh
python3 quality_agent/review.py --report after.json --baseline before.json \
  --fail-on high --json --top 10 > review.json
```

| 参数 | 检查范围 |
|---|---|
| `--fail-on medium` | 中风险和高风险建议 |
| `--fail-on high` | 只计高风险建议 |
| 不传 `--fail-on` | 仅评审，发现问题仍返回 0 |

检查通过返回 0，达到指定风险阈值返回 1，命令行参数、报告或扫描错误返回 2。出错时请查看标准错误输出。省略 `--baseline` 会检查整个当前报告，重命名的文件可配合 `--rename` 对齐。请确保两份输入均未过滤、扫描范围及配置一致。

`--top` 只限制展示条数。阈值始终检查完整的建议列表。可独立使用 `--json`。评审格式版本为 `review_version: 1`。读取 `total_findings` 获取完整建议数，`gate.matched` 获取触发阈值的总数，`gate.passed` 表示是否通过。未设置阈值时 `gate` 为 `null`。每条 `findings` 含 `current`、可选的 `baseline`、重构建议和变化类型。变化类型 `current` 表示未指定基线，`unmatched` 表示未找到对应记录，`increased` 表示至少一项指标上升。指标 `cc`、`cognitive`、`depth` 分别代表圈复杂度、认知复杂度和嵌套深度。

## 在 iCode 内交互分析

先准备 `pyscn-mcp`。从本仓库构建后，在同一个终端运行以下命令。将 `project` 换成要评审的目录。安装 ZIP 时把 `plugin` 改为 ZIP 文件的绝对路径。

```sh
plugin="$PWD/quality_agent/icode"
server="$PWD/pyscn-mcp"
project="$PWD"
cd "$project"
icode plugin install "$plugin" --scope workdir --inactive
icode plugin configure kongzhenhit-code/python-quality --scope workdir \
  --bind-input "pyscn=$(python3 -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$server")"
icode plugin enable kongzhenhit-code/python-quality --scope workdir --select agent/reviewer
icode -a kongzhenhit-code/python-quality:agent/reviewer
```

在 iCode 0.42.0 中核对提示，首次启动按 F4 配置模型。可提问“请找出 src 目录中最值得拆分的三个函数，给出代码位置、重构顺序和需要保留的行为测试”。插件允许通过本地 MCP 分析复杂度、重复代码、类耦合与不可达代码。分析结果和读到的源码可能发给所选模型。需要完全离线时使用命令行模式。

## 验证

```sh
python3 -m unittest discover -s quality_agent -p 'test_*.py' -v
icode plugin validate quality_agent/icode
```
