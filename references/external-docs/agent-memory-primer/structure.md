# 上下篇知识体系骨架与延伸资料索引

> 本文档提炼自上下两篇原文的结构与核心概念，用于快速查阅理论坐标系、工业实现流派和原始出处链接。

---

## 一、上篇骨架：认知理论视角与上下文工程

### 1. Agent Memory 的双源思想
- **认知科学路线**：Generative Agents (2023.04) 提出记忆流（时间戳日志 + 检索 + 反思归纳）；CoALA (2023.09) 将人类认知记忆分类系统化引入语言智能体。
- **计算机系统/工程路线**：LangChain (2022) 将 memory 模块化；MemGPT (2023.10) 借用操作系统分层内存与换页调度隐喻，让 LLM 突破上下文窗口限制。
- **概念辨析**：区分参数记忆（基模权重，不属 Agent Memory 控制范围）、短期上下文 Context、外部知识库 RAG 与显式长期记忆系统。

### 2. CoALA 四类记忆（按认知功能划分，非强制物理分库）

| 记忆类型 | 周期 | 职责 | 典型例子 |
| --- | --- | --- | --- |
| **工作记忆（Working）** | 短期 | 当前任务活动状态，承载于当前会话 Context | 本轮临时格式要求、当前工具输出 |
| **情景记忆（Episodic）** | 长期 | 过去具体经历、时间、行为与结果 | 某日升级依赖导致构建失败并回滚的经历 |
| **语义记忆（Semantic）** | 长期 | 提炼后的事实、概念、规律、用户画像（可由情景归纳而来） | “数据库连接池耗尽会导致登录失败”、项目架构约定 |
| **程序性记忆（Procedural）** | 长期 | 如何执行任务的固定流程/模板/Skills/规则（不宜被静默改写） | 审批流程、发布步骤、Skills、系统规则 |

### 3. 记忆与上下文（Context）的关系及狭义上下文工程
- **关系**：四类记忆描述“功能归属”；Context 是“本轮实际送入模型的信息集合”，可同时承载工作记忆和从三类长期记忆调取的结果。
- **上下文管理四策略**（LangChain 归纳：`Write / Select / Compress / Isolate`）：
  1. **上下文缩减（Reduction）**：裁剪冗余输出、LLM 摘要压缩（有损）；
  2. **上下文卸载（Offloading）**：把原文落到外部存储，上下文只留最小标识指针，可按需取回；
  3. **上下文隔离（Isolation）**：子 Agent 独立消费过程上下文，仅向主干返回结果，防止注意力涣散。

### 4. 社区实践洞察：Coding Agent vs Personal Agent 的本质分化
- **Coding Agent（工作台）**：任务驱动、代码感知（路径/符号/报错）、痛点是上下文过载与过时代码事实误导。
- **Personal Agent（第二大脑）**：用户驱动、自然语义沉淀、痛点是记忆污染、前后矛盾与脑补偏好。
- **共通核心陷阱**：“记不记得住不重要，重要的是**不要在不该提的时候硬塞旧事**；旧事已变但检索到了仍当真；全局记忆拆掉了新开对话本来想建立的隔离隔板。”

---

## 二、下篇骨架：工程实践架构与典型系统拆解

### 1. 接入形态与黑盒原则
- **两种形态**：外挂记忆服务（Mem0 / Zep / Letta，经 SDK/API/MCP 接入） vs Agent 内置记忆（Claude Code / Hermes）。
- **核心原则**：**接口窄而稳定，暴露给模型的操作少而简单**（基本收敛为写入、检索、修改/删除 + 作用域标识）。既符合软件工程接口与实现分离，也保护 LLM 有限的“注意力预算（attention budget）”。

### 2. 四个通用功能组件与三条数据流

| 组件 | 归属数据流 | 核心职责 |
| --- | --- | --- |
| **写入器（Writer）** | **输入流**：触发（同步/异步）→ 筛选 → 提取 → 与已有记忆比对 → 落库 | 宁缺毋滥，只记环境查不到的；按需提炼为原文/摘要/原子事实/实体关系 |
| **存储与索引（Store & Index）** | 底座 | 保存内容 + 关键元数据（作用域、时间、来源追溯），建立检索路径（向量 / FTS / 文件索引 / 图） |
| **管理器（Manager）** | **维护流**：整理 → 合并（情景→语义）→ 失效标记 → 衰减遗忘 | 维持记忆准确与精简；负责用户可见可改可删治理、操作日志与回滚能力 |
| **检索器（Retriever）** | **输出流**：触发（初加载 / 中间件 / 工具）→ 构造查询 → 先过滤作用域再召回 → 排序筛选 → 注入 | 按相关性/近因性/重要性排序，设阈值与拒答能力，宁缺勿滥 |

- **RAG vs Agent Memory**：RAG 主要是只读的输出流（知识库离线构建）；Agent Memory 包含完整的输入流 + 维护流 + 输出流，RAG 常作为其检索器组件存在。

### 3. 记忆与上下文的交接（双向）
- **注入位置的两大权衡**：
  1. **前缀缓存（KV Cache）**：会话内不变的静态记忆快照放前面（如 system prompt），每轮动态变化的内容放后面，避免每轮击穿缓存；
  2. **指令权限与安全**：越靠近 system prompt 越易被当作高权限指令；含外部或历史对话内容的记忆应作为普通参考数据，避免指令劫持。
- **注入方式**：索引常驻、详情按需（如 Claude Code 仅常驻 `MEMORY.md` 前 200 行 / 25KB）。
- **反向交接（上下文 → 记忆）**：在上下文即将满或压缩清理工具输出前（如 MemGPT 内存压力提醒、Claude API context editing），将关键信息先卸载写入长期记忆。

### 4. 五类典型实现对比

| 路线 / 代表 | 写入与提取 | 存储与索引 | 管理与演进 | 检索与交接 | 关键启示 / 局限 |
| --- | --- | --- | --- | --- | --- |
| **操作系统派**<br>MemGPT / Letta | 模型调工具写入 | 主上下文 + Recall（对话原文）+ Archival（归档库） | 内存压力提醒 + 递归摘要 + 后台 Sleep-time Agent | 模型调工具分页检索 | 占用模型推理步数，强依赖基模能力 |
| **记忆中间件派**<br>Mem0 / Mem0g | 异步流水线，LLM 抽原子事实 | 向量库（或图库）+ `user/agent/run_id` 作用域 | LLM 与旧记忆比对裁决：`ADD / UPDATE / DELETE / NOOP` | 语义检索 + 作用域过滤 + 可选重排 | 流水线解耦清晰，但依赖向量服务与额外基础设施 |
| **知识图谱派**<br>Zep (Graphiti) | LLM 抽实体与关系，保留原始 episode | 时序知识图谱 + **双时间线**（事件时间线 + 录入时间线） | 冲突不删旧边，标记失效时间，保留完整历史 | 语义 + BM25 + 图 BFS 混合召回后重排 | 时序推理与溯源强，但架构最重 |
| **文件系统派**<br>Claude Code / Hermes | 人工规则 + 模型写笔记 | Markdown 文件 + 索引文件（按目录/仓库隔离） | Claude：模型改删 + `/memory` 审阅；Hermes：硬字符上限逼迫合并取舍 | 索引/快照常驻保缓存，主题文件或历史会话按需读 | 极简透明；Letta 实验显示纯文件检索在 LoCoMo 上可达 74.0%（超 Mem0g 68.5%） |
| **产品级后台综合**<br>ChatGPT Dreaming | 显式 saved memories + 后台跨会话综合 | 记忆与聊天记录分离 | Dreaming 后台持续更新状态 + 记忆摘要页可见可改 + 临时对话隔离 | 仅在可能有帮助时按需查找 | 强调“随时间保持更新”（过期事件）与临时对话隔板 |

### 5. 评测基准与核心维度
- **LoCoMo**（2024）：超长多会话召回，主测输出流。
- **LongMemEval**（ICLR 2025）：信息抽取、多会话推理、时间推理、**知识更新（测管理器）**、**拒答（测检索器不乱塞）**。
- **MemoryAgentBench**（ICLR 2026）：准确检索、测试时学习、长程理解、**选择性遗忘**。

### 6. 设计好记忆系统的核心收束原则
1. **先问必要性**：能从代码/文档/git 直接查到的不记；可从朴素文件式起步。
2. **接口窄而稳定**：黑盒封装，保护模型注意力预算。
3. **写入器**：只记环境查不到的；不可信外部来源不直接进长期记忆。
4. **存储与索引**：优先保留作用域、时间、来源追溯三类元数据。
5. **管理器**：冲突以新为准且旧的标记失效不物理删；重活放后台；原生容量上限逼迫取舍；对用户可见可改可删。
6. **检索器**：先滤作用域再算相关性；不够相关宁可不返回。
7. **上下文交接**：索引常驻详情按需；静态放前保缓存、动态放后；外部/历史记忆标为参考数据而非高权限指令。

---

## 三、原始论文与官方文档延伸索引

### 学术论文
- CoALA: <https://arxiv.org/abs/2309.02427>
- Generative Agents: <https://arxiv.org/abs/2304.03442>
- MemGPT: <https://arxiv.org/abs/2310.08560>
- Memory in the Age of AI Agents (Survey): <https://arxiv.org/abs/2512.13564>
- Mem0: <https://arxiv.org/abs/2504.19413>
- Zep / Graphiti: <https://arxiv.org/abs/2501.13956>
- LoCoMo: <https://arxiv.org/abs/2402.17753>
- LongMemEval: <https://arxiv.org/abs/2410.10813>
- MemoryAgentBench: <https://arxiv.org/abs/2507.05257>
- 进一步阅读：A-MEM (<https://arxiv.org/abs/2502.12110>)、MemOS (<https://arxiv.org/abs/2507.03724>)、HippoRAG (<https://arxiv.org/abs/2405.14831>)、MemoryBank (<https://arxiv.org/abs/2305.10250>)

### 工程文档与博客
- Anthropic Context Engineering: <https://www.anthropic.com/engineering/effective-context-engineering-for-ai-agents>
- Manus Context Engineering: <https://manus.im/blog/Context-Engineering-for-AI-Agents-Lessons-from-Building-Manus>
- Claude Code Memory: <https://code.claude.com/docs/en/memory>
- Claude API Context Editing: <https://platform.claude.com/docs/en/build-with-claude/context-editing>
- Hermes Agent Memory: <https://hermes-agent.nousresearch.com/docs/user-guide/features/memory>
- Letta Sleep-time Agents: <https://docs.letta.com/guides/agents/architectures/sleeptime>
- Letta Filesystem Benchmark: <https://www.letta.com/blog/benchmarking-ai-agent-memory>
- Zep Context Retrieval & Benchmark Critique: <https://help.getzep.com/v4/retrieving-context> / <https://www.getzep.com/blog/lies-damn-lies-statistics-is-mem0-really-sota-in-agent-memory/>
- OpenAI ChatGPT Dreaming: <https://openai.com/index/chatgpt-memory-dreaming>
