# 云智科技 MVP Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** 在现有 ezBookkeeping 上完成云智科技品牌化的可上线 MVP，复用已有登录、账户、分类、交易和统计功能，补充企业工作台展示与持久化部署说明。

**Architecture:** 保持现有 Vue/Vuetify 桌面应用和 Go API 架构，不新增权限子系统。通过现有配置和页面扩展品牌信息，首页聚合已有统计数据；SQLite、附件和日志继续由 Docker volume 持久化。

**Tech Stack:** Vue 3, TypeScript, Vuetify, Vite/Rolldown, Go, SQLite, Docker.

**Spec:** `docs/yunzhi-enterprise-accounting-plan.md`

## Global Constraints

- 首版不实现角色权限。
- 优先复用现有页面、stores、API 和组件。
- 不新增第三方依赖。
- 本地构建必须成功，浏览器不得出现前端运行时异常。
- Docker 数据目录必须可通过宿主机 volume 持久化。

---

### Task 1: 品牌配置

**Files:**
- Inspect/modify: `src/consts/asset.ts`, `src/locales/zh-cn.ts`, `src/views/desktop/LoginPage.vue`, `src/views/desktop/HomePage.vue`
- Test: local browser smoke check

- [ ] 增加云智科技显示名称和品牌文案，复用现有 Logo 资源。
- [ ] 登录页显示“云智科技企业记账平台”。
- [ ] 首页标题和导航显示云智科技名称。
- [ ] 运行 `npm run build`。

### Task 2: 首页 MVP 工作台

**Files:**
- Modify: `src/views/desktop/HomePage.vue`
- Reuse: existing stores and chart components
- Test: local browser smoke check

- [ ] 在首页保留现有统计功能。
- [ ] 增加企业工作台标题、快速记账入口和费用明细入口。
- [ ] 增加待处理/最近记录区域，数据为空时显示明确空状态。
- [ ] 运行 `npm run build`。

### Task 3: 企业基础资料最小入口

**Files:**
- Inspect/modify: existing desktop settings/account/category routes and pages
- Test: router navigation smoke check

- [ ] 确认账户、分类、标签和用户资料入口可从桌面导航访问。
- [ ] 将导航文案统一为企业记账场景可理解的名称。
- [ ] 不新增权限判断。
- [ ] 运行 `npm run build`。

### Task 4: SQLite 与 Docker 持久化

**Files:**
- Inspect/modify: `Dockerfile`, `docker-compose.yml`, `docs/yunzhi-enterprise-accounting-plan.md`
- Test: Docker configuration inspection

- [ ] 确认 SQLite 数据库路径对应容器内可挂载目录。
- [ ] 确认附件、导出文件和日志目录可挂载。
- [ ] 更新一条简洁的 8100 端口 Docker 部署命令。
- [ ] 验证配置中没有覆盖数据库文件的匿名 volume。

### Task 5: 首版验证

- [ ] 运行 `npm run build` 并确认退出码为 0。
- [ ] 启动 `npm run serve:dist -- --host 127.0.0.1 --port 4173`。
- [ ] 浏览器打开 `/desktop.html`，确认 `#app` 非空。
- [ ] 确认不再出现 `init_runtime_core_esm_bundler is not a function`。
- [ ] 运行 `git diff --check`。
