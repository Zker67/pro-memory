# gui/brand — 应用图标

`icon.svg` 是 Pro Memory 图标的唯一来源：深色纸墨底，叠放的两页笔记，琥珀色书签表示「记住的」。

| 文件 | 作用 |
| --- | --- |
| `icon.svg` | 图标源文件，1024 × 1024 |
| `brand.go` | 嵌入 `icon.svg`，导出 `IconSVG` 和解析好的 `Logo`（顶栏左上角的小图标用它） |
| `gen/main.go` | 把 `icon.svg` 画成打包用的 `resources/icon.png`（1024 × 1024） |

改了 `icon.svg` 之后，在 `gui/` 下重新生成 PNG，再打包：

```bash
go run ./brand/gen
go tool mygo build
```

生成时会检查 SVG 里有没有 MyGo 画不了的写法（滤镜等），有就报错退出。
