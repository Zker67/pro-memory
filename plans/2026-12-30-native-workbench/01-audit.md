# 原生记忆与会话的差距 [done]

[总览](00-overview.md) · [目标交互](02-experience.md) · [验证任务](03-delivery.md)

2026-12-30，核对仓库 `207745f`、本机 GUI 和 CLI 0.4.0、发布预览及[上游三仓页面源码](../../references/surveys/2026-12-30-native-workbench.md)。源码链接固定到改造前的提交，改造结果见[实施报告](09-implementation-report.md)。下文只保留汇总。截图来自合成数据，未操作真实桌面，未验证上游运行速度。版本号相同不能证明本机二进制逐字节对应当前提交。

## 首要缺口 · 没有先确认本机客户端用哪一份

桌面程序可使用不同于终端 PATH 的内置 CLI。两代目录可以同时存在，且旧库的文件修改时间可能更晚。应优先核对配置和当前入口的有效启动信息。

[现有发现规则](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/nativememory/discovery_paths.go#L302)与 CLI 实测均表明两代来源能一起进清单。当前会话的路径能证明这次桌面摘要与笔记的归属，不能据此认定独立 CLI 的来源、所有线程数据库归属或每条记录都进入过上下文。先确定每种资料的当前来源，再讨论条目数。下文为旧程序混合清单的诊断数据。

## 一、为什么看起来像两个产品

发布校验目录 `bin/release-check/preview/` 的 `native.png` 和 `history.png` 同为 1320×820。`native-small.png` 为 920×600。大图里会话已能看到项目、条件、预览、命中和正文。原生样例选中一篇只有一句话的 MEMORY.md，仍把返回记忆、项目、全局记忆、审核、管理、发现、路径、添加和搜索排在阅读区上方。小图的条目与详情从约 y=223 才开始，首行正文约 y=310。短文显空，长文可读高度不足。单来源样例还绕过了真实用户最难用的多来源选择。

| 用户动作 | 会话或已有能力 | 原生页的实际差距与依据 |
|---|---|---|
| 从顶栏进入，再切走 | [会话](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/history/page.go#L142)有独立栏宽、抽屉和全屏，外壳保留访问过的页 | [外壳](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/shell/app.go#L86)路由到记忆子视图，[离开即关闭](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/view.go#L23)，[重新创建工作区](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_navigation.go#L164)。同面板切客户端能记位置，跨到会话再回缺少同等保证 |
| 缩窗、打开详情 | [通用三栏](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/kit/workbench.go#L39)支持拖拽、窄窗抽屉和全屏 | [目录固定 171](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native.go#L85)，[列表先占满再缩到 238–340](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native_reader.go#L33)，打开一项后行宽和信息一起变，窄窗还留着整列目录 |
| 找客户端和项目 | [会话侧栏](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/history/sidebar.go)按客户端、项目和数量定位 | [原生目录](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native.go#L55)按有无来源分组，默认首个客户端。无全部客户端阅读入口。项目、范围、来源分散在三个位置，多来源菜单以路径区分，收起只见末级名称 |
| 筛选与排序 | 会话有生效条件、时间、排序、结果数 | [NativeInput](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/shared/types.go#L57)缺内容类型、日期及排序。[服务先按时间切页](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/shared/native_search.go#L91)，[页面再倒序排 Kind](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native.go#L350)，摘要在记忆前，跨页分组失真。[每页 20 条](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared.go#L164)，千条记录需要翻数十页才能遍历 |
| 看上下文和长文 | [会话阅读](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/history/reader_style.go#L210)已有 Markdown、复制链接、命中高亮和原文回退 | [原生阅读](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native_reader.go#L62)打开后隐藏列表片段，正文按 1,800 字纯文本分段。可复制、回命中、前后翻段，缺全文定位、章节和高亮。标题与来源挤到单行 |
| 查不到时判断原因 | [统一检索](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_find.go#L248)已有按缺口进入续扫和空批文案 | [原生聚合](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native.go#L321)只报跳过数，要求自行找单来源。[空批](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native_reader.go#L19)可同时出现「没有匹配的记忆」和「继续扫描」。[发现阶段](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/shared/native_catalog.go#L206)有跳过失效项目或发现失败后继续的路径，未必出现在读取缺口中 |
| 核对、采纳、纠错 | [事实追溯](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_trace.go#L57)能回原生证据或会话，[原件编辑](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native_editor.go#L41)已有确认和备份 | [阅读区动作](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_native_actions.go#L14)直接按类型堆在页脚，复制引用只在跨项目分支。未形成从原生项回同线程、到已采纳结论再返回的通路。新开编辑会清空输入，需覆盖离开保护和冲突保稿 |

## 二、为什么找不到真正的记忆

通过无关键词的元数据列表和已授权的本地格式核实问题。公开报告只保留可复现的结构和行为，不列个人库统计。

| 核查 | 观察 | 影响 |
|---|---|---|
| Codex 无关键词 | 摘要和指令可能占满前两页 | 用户几乎只看到摘要标题。列表无词仅取元数据是应保留的隐私约束 |
| 旧、新线程库 | 不同代的存储可以含有同一线程，但摘要和记忆字段不同。[分类代码](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/nativememory/database.go#L198)只要有摘要就返回 summary，合成正文仍有两段 | 只有当前库中的混合记录才应展示两段内容 |
| 文件与线程 | 不同目录可能有同名文件。[无词按载体去重](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/nativememory/reader.go#L69)，[有词的线程按 ID 和两字段内容去重](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/nativememory/database.go#L209) | 同名不能证明内容重复。搜索和浏览的物理结果数也不能直接比较 |
| 补充笔记 | [自动发现](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/nativememory/discovery_paths.go#L302)只列旧版 notes。新版 memories_v2/extensions/ad_hoc/notes 可含补充 Markdown，候选列表未列该目录。[目录格式](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/nativememory/formats.go#L134)另有通用判断 | 确认为自动发现缺口，需逐个复核可读性、隐藏策略和写回约束 |
| 其他客户端 | 仅支持指令或仅能核实项目规则的客户端也可有可见条目 | 来源数、资料数与真正的记忆数需要分别显示 |

[客户端清单](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/pkg/app/shared_find.go#L27)来自会话来源注册表，部分能力仅写在提示中。33 个入口有不同的自动识别、手动补充、仅指令和无可靠本地格式边界。[逐端记录](../../references/external-repos/2026-12-30-native-library.md)应转成可回归的能力与实测对照。

## 三、为何翻页也要等

顺序启动 CLI，执行 `pro-memory memory native-list --limit 20 --offset N --json`，依次取 N=0、20、0，无关键词，单并发。单位毫秒，含进程启动和 JSON 解析。仅作问题定位，不是 GUI 数据或分位数。

| 范围 | 首页 | 第二页 | 再取首页 |
|---|---:|---:|---:|
| 当前及全局，仅 Codex | 148 | 140 | 133 |
| 当前及全局，全部客户端 | 930 | 878 | 881 |
| 全部项目，全部客户端 | 4,127 | 4,372 | 4,144 |

[聚合路径](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/shared/native_search.go#L126)每页重新枚举、并行扫描、去重排序并复核授权，再截取请求页。扩大范围还会[遍历活跃项目](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/internal/shared/native_catalog.go#L197)。这解释了为什么不能简单在每次按键时重跑整库。各阶段耗时占比、GUI 首屏耗时和缓存收益须另测。

## 四、上次验收没有覆盖的任务

[已有用例](https://github.com/Zker67/pro-memory/blob/207745f781c825a5b4e591ac46901800f75a54a4/gui/views/memories/shared_library_test.go#L367)验证了按需读、客户端切换、复制本段和局部恢复。[发布核验](../2026-12-29-cross-client-memory/26-release-gate.md#L46)验证了逐源抽样、权限和临时副本写回。需要补上混合库的找回率、切往会话后的恢复、重复来源归因、跨段阅读、部分结果续扫、撤权和真实尺寸下完成任务的证据。
