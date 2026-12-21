# 前端第三方檔案

執行時不從 CDN 載入；以下檔案取自 npm 官方套件，原樣複製未修改。

| 套件 | 版本 | 來源檔案 | 授權 |
| --- | --- | --- | --- |
| preact | 10.29.8 | `dist/preact.module.js`、`hooks/dist/hooks.module.js` | MIT（`preact-10.29.8/LICENSE`） |
| htm | 3.1.1 | `dist/htm.module.js` | Apache-2.0（`htm-3.1.1/LICENSE`） |
| marked | 18.3.0 | `lib/marked.esm.js` | MIT（`marked-18.3.0/LICENSE`） |
| dompurify | 3.5.0 | `dist/purify.es.mjs` | MPL-2.0 OR Apache-2.0（`dompurify-3.5.0/LICENSE`、`LICENSE-MPL`） |
| geist | 1.9.2 | npm `geist`：`dist/fonts/geist-sans/Geist-Variable.woff2` | OFL-1.1（`geist-1.9.2/LICENSE`） |
| @fontsource-variable/jetbrains-mono | 5.3.0 | npm `@fontsource-variable/jetbrains-mono`：`files/jetbrains-mono-latin-wght-normal.woff2` | OFL-1.1（`jetbrains-mono-5.3.0/LICENSE`） |

SHA-256：

    3626eba547294501c8a4d662c7d9ea3b49734409a4c5a1ccf12fa86429b1687e  geist-1.9.2/Geist-Variable.woff2
    18be452724bfdc236c074ca94a249a7f41a86752c7d04ab258ce9ed5651f6a7e  jetbrains-mono-5.3.0/JetBrainsMono-Variable-latin.woff2

    a6ee626f2d01570592dd569a792e3f050154aa02890eead8c223fa3ed5aa3d5a  preact-10.29.8/hooks.module.js
    c30e721ebfdc6e2ad4c18c14d2dfb82667829c8aec27de1207774e3fc16858a8  preact-10.29.8/preact.module.js
    ab33dd3f38059b9be4d5f5350128eefb2356639c4e0bbe9d9e8b3ba75847e9e4  htm-3.1.1/htm.module.js
    4d2d824f3035e79b6887380d88c6c9ca0958215d1f4f6c053c562d60babc7172  marked-18.3.0/marked.esm.js
    5e8c53cd086a012531fc754ee6a7ad7a02e8a06fc4dadd805b912e128c3f6c58  dompurify-3.5.0/purify.es.mjs

未收錄 source map（`.map`）；檔尾的 `sourceMappingURL` 註解只會讓開發者工具出現 404，不影響執行。
