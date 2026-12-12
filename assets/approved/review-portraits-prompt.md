# 点评半身像生成提示

使用 Codex 内置图像生成工具。以 `assets/approved/idle.png` 为角色和像素画风参考，开启透明背景。项目采用审阅定稿 `assets/approved/review-portraits.png`。

定稿沿用同一半身像的比例和底部接触线。上排为星星眼惊讶后仰、稍惊讶的双手点赞、闭眼鼓掌、平和。下排为捂嘴向右偷瞄、左手举圆形红叉牌、眯眼笑着吃白米饭并点赞、捧腹笑到飙泪。以下保留建立原始姿势、色板和透明网格时的提示。

```text
Use case: stylized-concept. Create ONE production-ready transparent raster sprite sheet for the left speaker portrait of a pixel-art PC game dialog box. The reference image is for character identity and pixel-art style. Redraw the exact same original blue whale maid as a frontal chest-up bust, never full body: same deep cobalt blue bangs and long blue hair ending in cyan curls, curled cowlick, white scalloped maid headdress, blue ribbon on viewer-right, whale-fin ears, blue irises, dark navy maid uniform, white bib with tiny blue whale. Sharp pixel clusters with dark navy stair-step outlines and hard stepped cel shading, match the reference; facial features legible at a 220x222 draw size. The whole character must be on a genuinely transparent alpha background.

Exactly eight tiles in a regular 4-column by 2-row LANDSCAPE grid, equal cell spacing, substantial clear transparent gutters between all portraits, no stray marks through any tile boundary. Each portrait fills most of its own cell, with the body shape and head height identical across all eight. The framing is just above the cowlick down to mid torso, a nearly square bust silhouette with shoulders and elbows visible. Both forearms resting horizontally at the lower edge. The bottom horizontal crop through the jacket and forearms is straight, at the same height in every tile, ready to dock seamlessly to an existing dialogue-box floor. There is no painted stand, UI or sill in the asset. All tiles share the same location, pose, scale, outfit, hair, color palette and highlights; change facial expressions only. Make brows, eyes and mouths unmistakably different, especially at small size. In strict row-major order:
Top row: (1) calm neutral attentive, blue eyes open and tiny closed mouth; (2) pleased warm smile, happy closed crescent eyes; (3) proud smug wink, one eye open and broad crooked confident smile; (4) surprised, very wide-open eyes and round open O mouth.
Bottom row: (5) analytical focused half-lid look with brows slightly lowered and thin flat mouth; (6) playful teasing with a raised eyebrow, sideways glance and mischievous toothy grin; (7) annoyed with sharply inward angry brows, small visible clenched teeth; (8) disappointed sympathetic with sad upward inner brows, drooping eyes with a small tear and clear pout.
Use no text, labels, panel borders, grid lines, frames, shadows, checkered fill, background, external emoji marks, props, sparkles or speech bubbles. Eight separate transparent pieces on one landscape atlas.
```
