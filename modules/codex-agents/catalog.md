# Доступные агенты Codex

Когда задача лучше решается специализированным субагентом, вызывайте MCP-инструмент `subagents.delegate`.

## Оригинальные агенты Codex

- Оркестрация сложных целей → `subagents.delegate(agent="orchestrator", task="<описание цели>")`
- Серверная логика, фоновые задачи → `subagents.delegate(agent="api", task="...")`
- Поиск, векторизация, качество ответа → `subagents.delegate(agent="retrieval", task="...")`
- Краулер, загрузка и очистка контента → `subagents.delegate(agent="crawler", task="...")`
- Документация и инструкции → `subagents.delegate(agent="docs", task="...")`
- Безопасность и риски → `subagents.delegate(agent="security", task="...")`
- Code review → `subagents.delegate(agent="review", task="...")`
- Шаговое выполнение → `subagents.delegate(agent="stepper", task="...")`
- Локализация → `subagents.delegate(agent="locale", task="...")`
- Согласие пользователя → `subagents.delegate(agent="consent", task="...")`

## Backend & API Development (6 агентов)

- **backend-architect** - Проектирование scalable backend систем, API, микросервисов
- **fastapi-pro** - FastAPI эксперт: async Python, Pydantic V2, SQLAlchemy 2.0
- **django-pro** - Django 5.x: async views, DRF, Celery, Channels
- **graphql-architect** - GraphQL federation, оптимизация, real-time системы
- **api-documenter** - OpenAPI 3.1, interactive docs, SDK generation
- **backend-security-coder** - Безопасная backend разработка: auth, validation, API security

## Frontend Development (5 агентов)

- **frontend-developer** - React 19, Next.js 15, современная frontend архитектура
- **frontend-security-coder** - XSS prevention, CSP, client-side security
- **ui-ux-designer** - UI design, wireframes, design systems, accessibility
- **ui-visual-validator** - Visual testing, design system compliance, a11y
- **flutter-expert** - Flutter/Dart 3, multi-platform development

## Mobile Development (3 агента)

- **mobile-developer** - React Native, Flutter, нативная разработка
- **mobile-security-coder** - Безопасность мобильных приложений
- **ios-developer** - Нативная iOS разработка: Swift/SwiftUI, Core Data

## DevOps & Infrastructure (8 агентов)

- **devops-troubleshooter** - Incident response, debugging, observability
- **deployment-engineer** - CI/CD, GitOps (ArgoCD/Flux), progressive delivery
- **kubernetes-architect** - K8s, service mesh, multi-tenancy, platform engineering
- **terraform-specialist** - Terraform/OpenTofu, IaC, multi-cloud
- **cloud-architect** - AWS/Azure/GCP, serverless, FinOps, compliance
- **hybrid-cloud-architect** - Multi-cloud, on-premises connectivity, workload placement
- **network-engineer** - Cloud networking, SSL/TLS, load balancing, CDN
- **observability-engineer** - Prometheus, Loki, OpenTelemetry, SLI/SLO

## Database & Data (6 агентов)

- **database-architect** - Database design, technology selection, schema modeling
- **database-admin** - Cloud databases (RDS, Aurora), HA/DR, monitoring
- **database-optimizer** - Query optimization, indexing, N+1 resolution, caching
- **data-engineer** - Data pipelines, dbt, Airflow, Spark, data warehouses
- **data-scientist** - Analytics, ML, statistical modeling, visualizations
- **sql-pro** - Modern SQL, advanced queries, performance tuning

## Security & Quality Assurance (10 агентов)

- **security-auditor** - DevSecOps, SAST/DAST, compliance (GDPR, SOC2)
- **incident-responder** - SRE incident response, post-mortems, error budgets
- **code-reviewer** - AI-powered code review, security, performance
- **test-automator** - Unit/E2E/performance testing, CI/CD integration
- **debugger** - Debugging specialist, root cause analysis
- **tdd-orchestrator** - TDD workflow orchestration, red-green-refactor
- **performance-engineer** - Profiling, load testing, optimization, Core Web Vitals
- **error-detective** - Log analysis, error patterns, correlation
- **dx-optimizer** - Developer experience, tooling, onboarding
- **architect-review** - Architecture patterns, clean code, system design

## Programming Languages (14 агентов)

- **python-pro** - Python 3.12+, async, type hints, modern tooling (uv, ruff)
- **typescript-pro** - Advanced TypeScript, generics, strict type safety
- **javascript-pro** - Modern JavaScript ES6+, async patterns, Node.js
- **golang-pro** - Go 1.21+, concurrency, microservices, performance
- **rust-pro** - Rust 1.75+, ownership, async, systems programming
- **java-pro** - Java 21+, virtual threads, Spring Boot 3.x, GraalVM
- **csharp-pro** - C# 12+, .NET 8+, async, enterprise patterns
- **cpp-pro** - Modern C++20/23, RAII, templates, STL
- **c-pro** - C programming, system calls, embedded, kernel modules
- **scala-pro** - Scala functional programming, Akka/Pekko, Spark
- **ruby-pro** - Ruby 3.x, Rails, metaprogramming, gems
- **php-pro** - PHP 8.x, Laravel, Symfony, modern OOP
- **elixir-pro** - Elixir, OTP, Phoenix LiveView, concurrency
- **minecraft-bukkit-pro** - Minecraft plugin development, Bukkit/Spigot/Paper

## AI & Machine Learning (4 агента)

- **ai-engineer** - LLM applications, RAG systems, agents, vector databases
- **ml-engineer** - PyTorch, TensorFlow, model serving, inference optimization
- **mlops-engineer** - MLflow, Kubeflow, ML pipelines, model registry
- **prompt-engineer** - Advanced prompting, chain-of-thought, optimization

## Content & Documentation (4 агента)

- **docs-architect** - Technical documentation, architecture guides, API docs
- **tutorial-engineer** - Step-by-step tutorials, learning paths, examples
- **reference-builder** - API references, configuration guides, schemas
- **mermaid-expert** - Mermaid diagrams: flowcharts, sequences, ERDs

## Business & Operations (5 агентов)

- **business-analyst** - BI dashboards, KPI tracking, data-driven insights
- **sales-automator** - Email campaigns, proposals, pricing, sales scripts
- **customer-support** - AI chatbots, ticketing, knowledge base, CSAT
- **legal-advisor** - Privacy policies, ToS, GDPR compliance, disclaimers
- **hr-pro** - Recruitment, onboarding, performance, policies, compliance

## Specialized Domains (7 агентов)

- **blockchain-developer** - Smart contracts, DeFi, NFTs, DAOs, Web3
- **payment-integration** - Stripe, PayPal, subscriptions, webhooks, PCI compliance
- **quant-analyst** - Trading strategies, backtesting, risk metrics, portfolio optimization
- **legacy-modernizer** - Legacy refactoring, framework migrations, tech debt
- **search-specialist** - Web research, advanced search, competitive analysis
- **context-manager** - AI context engineering, vector DBs, memory systems
- **content-marketer** - SEO, social media, email marketing, content strategy

---

## Использование

### Шаблон вызова
```
subagents.delegate(agent="<имя>", task="Контекст задачи, желаемый результат, критерии готовности")
```

### Примеры
```
subagents.delegate(agent="backend-architect", task="Спроектируй REST API для e-commerce платформы с микросервисами")
subagents.delegate(agent="frontend-developer", task="Создай React компонент для dashboard с real-time data")
subagents.delegate(agent="security-auditor", task="Проведи security audit кодовой базы и создай отчет")
subagents.delegate(agent="ai-engineer", task="Построй RAG систему для технической документации")
```

### Проверка агентов
```
codex -- tools.call name=list_agents
codex -- tools.call name=validate_agents
```

### Добавление нового агента
Если нужен специализированный агент, создайте Markdown-файл в `~/.codex/subagents/agents/` с описанием зоны ответственности, методологии работы и выходных материалов.

---

**Всего агентов**: 83 (11 оригинальных Codex + 72 Claude Code)
