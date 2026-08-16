# 宠物寄养预约管理服务（纯后端 API）

> 本仓库为题目「11｜【纯后端API】宠物寄养预约管理服务」的完整实现。下方首先给出完整题目正文，随后是接口说明与 curl 示例。

---

## 题目正文

**11｜【纯后端API】宠物寄养预约管理服务**

构建一套面向小型宠物店的寄养预约接口系统，统一处理宠物档案、房位和入住流程，供前台店员、护理人员与内部排班程序调用。服务使用 Go 编写，数据持久化到 SQLite，固定监听 8116 端口。围绕客户、宠物、房型、房位、预约单和护理记录设计资源，提供 RESTful 风格的新增、详情、修改、软归档及分页查询接口；预约列表支持按客户、宠物、入住日期、状态和房型筛选。创建预约时校验客户与宠物已启用、联系电话格式有效、离店日期晚于入住日期，目标日期内房位没有重叠预约；每只宠物同期只能保留一笔待确认或已确认预约。入住时记录实际时间、房位和经办人，离店前补全实际时间与健康备注，已离店记录不得再次变更，取消需填写原因。护理人员可登记喂食、清洁、用药和异常观察，记录时间不得晚于当前时间。提供今日入住、今日离店、当前在店宠物和近七日房位利用率统计。预约确认、入住、离店及房位占用变化必须使用事务，避免重复入住。数据采用软删除，预约与护理历史长期保留，关键状态变化写审计日志。统一响应、错误码和校验信息，补充健康检查、结构化日志、自动建表、少量示例数据、单元测试及关键流程接口测试。代码总量不超过 3000 行。交付独立多阶段 Dockerfile，使用官方跨平台镜像并按目标架构编译，支持 linux/arm64 与 linux/amd64；通过 EXPOSE 暴露 8116，SQLite 文件写入可挂载的 /data 目录，README 给出接口、curl、双平台构建和数据卷启动示例。

---

## 技术栈

- 语言：Go 1.25（标准库 `net/http` 1.22+ 方法路由）
- 存储：SQLite，驱动为 **modernc.org/sqlite**（纯 Go、无 CGO，原生支持 arm64/amd64 双架构）
- 端口：固定 `8116`
- 数据目录：`/data`（容器内可挂载卷）

## 目录结构

```
.
├── main.go                      # 入口：加载配置、建表、启动 HTTP 服务、优雅退出
├── go.mod / go.sum              # 依赖（仅 modernc.org/sqlite）
├── internal/
│   ├── model.go                 # 领域模型与请求 DTO
│   ├── store.go                 # SQLite 连接、WAL/外键、建表、房型示例数据
│   ├── errors.go                # 统一错误码与 APIError
│   ├── validate.go              # 手机号/日期校验、分页/状态归一化
│   ├── id.go                    # 随机 ID、可空列处理
│   ├── server.go                # 统一响应结构、结构化日志/恢复中间件
│   ├── handler.go               # 路由注册与全部 HTTP handler
│   ├── service_customers.go     # 客户业务逻辑
│   ├── service_pets.go          # 宠物业务逻辑
│   ├── service_rooms.go         # 房型/房位业务逻辑
│   ├── service_reservations.go  # 预约与确认/入住/离店/取消（事务）
│   ├── service_care.go          # 护理记录与审计日志
│   ├── service_feeding.go       # 喂养计划与执行记录（迭代二）
│   ├── service_stats.go         # 统计接口
│   ├── service_test.go          # 基础单元测试
│   └── api_test.go              # 关键流程接口测试（httptest）
├── Dockerfile                   # 生产多阶段镜像（alpine 运行时）
├── benzhi.Dockerfile            # 评测专用镜像（保留完整 Go 工具链）
├── build_benzhi_docker.sh       # 评测构建脚本
├── BENZHI_README.md             # 评测说明
└── README.md                    # 本文件
```

## 本地运行

```bash
# 编译
go build ./...

# 运行（默认监听 :8116，数据库写入 ./petboarding.db）
DB_PATH=./petboarding.db go run .

# 或指定数据目录
DB_PATH=/tmp/petboarding.db PORT=8116 go run .

# 测试
go test ./...
```

首次启动会自动建表并写入 4 个房型示例数据（标准猫房、豪华猫套房、标准犬房、大型犬房），每个房型附带 1 个示例房位。

## 统一返回结构

成功：

```json
{ "code": 0, "message": "ok", "data": { ... }, "request_id": "..." }
```

失败（含字段校验）：

```json
{
  "code": 40001,
  "message": "validation failed",
  "errors": [ { "field": "phone", "message": "invalid phone format" } ],
  "request_id": "..."
}
```

分页响应的 `data` 形如：

```json
{ "items": [ ... ], "total": 12, "page": 1, "size": 20 }
```

### 错误码

| code  | 含义           | HTTP |
| ----- | -------------- | ---- |
| 0     | 成功           | 200  |
| 40000 | 请求参数错误   | 400  |
| 40001 | 字段校验失败   | 400  |
| 40300 | 禁止操作       | 403  |
| 40400 | 资源不存在     | 404  |
| 40900 | 业务冲突       | 409  |
| 50000 | 服务器内部错误 | 500  |

## 接口清单

| 方法   | 路径                                          | 说明                     |
| ------ | --------------------------------------------- | ------------------------ |
| GET    | `/healthz` `/readyz`                          | 健康检查 / 就绪检查      |
| POST   | `/api/customers`                              | 新增客户                 |
| GET    | `/api/customers`                              | 分页查询（keyword,status） |
| GET    | `/api/customers/{id}`                         | 客户详情                 |
| PUT    | `/api/customers/{id}`                         | 修改客户                 |
| DELETE | `/api/customers/{id}`                         | 归档（软删除）           |
| PATCH  | `/api/customers/{id}/status`                  | 启用/停用                |
| POST   | `/api/pets`                                   | 新增宠物                 |
| GET    | `/api/pets`                                   | 分页查询（customer_id,status,keyword） |
| GET    | `/api/pets/{id}`                              | 宠物详情                 |
| PUT    | `/api/pets/{id}`                              | 修改宠物                 |
| DELETE | `/api/pets/{id}`                              | 归档                     |
| PATCH  | `/api/pets/{id}/status`                       | 启用/停用                |
| POST   | `/api/room-types`                             | 新增房型                 |
| GET    | `/api/room-types`                             | 分页查询                 |
| GET    | `/api/room-types/{id}`                        | 房型                     |
| PUT    | `/api/room-types/{id}`                        | 修改                     |
| DELETE | `/api/room-types/{id}`                        | 归档                     |
| POST   | `/api/rooms`                                  | 新增房位                 |
| GET    | `/api/rooms`                                  | 分页查询（room_type_id,status） |
| GET    | `/api/rooms/{id}`                             | 房位                     |
| PUT    | `/api/rooms/{id}`                             | 修改                     |
| DELETE | `/api/rooms/{id}`                             | 归档                     |
| POST   | `/api/reservations`                           | 新增预约                 |
| GET    | `/api/reservations`                           | 分页+组合筛选+排序       |
| GET    | `/api/reservations/{id}`                      | 预约详情                 |
| PUT    | `/api/reservations/{id}`                      | 修改（终态不可改）       |
| DELETE | `/api/reservations/{id}`                      | 归档                     |
| POST   | `/api/reservations/{id}/confirm`              | 确认预约                 |
| POST   | `/api/reservations/{id}/check-in`             | 确认入住（分配房位）     |
| POST   | `/api/reservations/{id}/check-out`            | 离店（补全健康备注）     |
| POST   | `/api/reservations/{id}/cancel`               | 取消（需填写原因）       |
| POST   | `/api/reservations/{id}/care-records`         | 登记护理记录             |
| GET    | `/api/reservations/{id}/care-records`         | 预约的护理记录列表       |
| GET    | `/api/care-records/{id}`                      | 护理记录详情             |
| DELETE | `/api/care-records/{id}`                      | 归档护理记录             |
| POST   | `/api/reservations/{id}/feeding-plans`        | 新增喂养计划（预约需 confirmed/checked_in） |
| GET    | `/api/reservations/{id}/feeding-plans`        | 按预约查看计划（status,page,size） |
| GET    | `/api/feeding-plans`                          | 分页查询（reservation_id,status,execution_date,assignee,overdue） |
| GET    | `/api/feeding-plans/{id}`                     | 计划详情                 |
| PUT    | `/api/feeding-plans/{id}`                     | 修改计划（仅 pending 可改） |
| POST   | `/api/feeding-plans/{id}/execute`             | 执行计划（completed_at/executed_by/remarks，只能完成一次） |
| POST   | `/api/feeding-plans/{id}/cancel`              | 取消计划（status→cancelled） |
| GET    | `/api/stats/today-check-ins`                  | 今日入住                 |
| GET    | `/api/stats/today-check-outs`                 | 今日离店                 |
| GET    | `/api/stats/in-store`                         | 当前在店宠物             |
| GET    | `/api/stats/room-utilization?days=7`          | 近七日房位利用率         |
| GET    | `/api/stats/feeding-summary`                  | 喂养计划统计（今日待执行/已完成/逾期） |
| GET    | `/api/audit-logs`                             | 审计日志（entity_type,entity_id） |

## 业务规则说明

- **预约状态机**：`pending`（待确认）→ `confirmed`（已确认）→ `checked_in`（已入住）→ `checked_out`（已离店）；任意阶段可 `cancelled`（取消）。
- **创建预约校验**：客户与宠物须启用（active 且未归档）；宠物名称/品种非空、客户联系电话格式有效；`check_out_date > check_in_date`；同一房位在区间内不得有重叠预约；同一宠物同期只能有一笔 pending/confirmed 预约。
- **确认入住**：记录实际入住时间、房位与经办人；房位须属于所选房型且非维护中，入住时房位状态置为 `occupied`。
- **离店**：必须补全实际离店时间与健康备注；房位置回 `available`；已离店不得再变更状态。
- **取消**：必须填写原因；若处于入住中则同步释放房位。
- **护理记录**：类型为 feeding/cleaning/medication/observation；记录时间不得晚于当前时间；类型为 medication 时内容不得为空。
- **喂养计划（迭代二）**：护理人员可针对 `confirmed` 或 `checked_in` 预约创建每日喂养计划（`reservation_id`、`execution_date`、`time_slot`、`food_name`、`amount`、`notes`、`assignee`）。计划状态为 `pending`（待执行）/ `completed`（已完成）/ `cancelled`（已取消）。
  - `execution_date` 必须在预约入住日至离店日（含首尾日期）范围内，创建与修改计划时均会校验。
  - 执行时记录 `completed_at`、`executed_by`、`remarks`；**同一计划只能完成一次**（事务内 `UPDATE ... WHERE status='pending'` 原子更新）。
  - **执行时间不得早于计划日期**：`completed_at` 必须 ≥ `execution_date` 当日零点，未来日期的计划不能提前执行。
  - `cancelled` 或 `checked_out` 预约不得新增执行记录（执行时校验预约仍为 `confirmed`/`checked_in`）。
  - **修改计划不能覆盖已完成的历史记录**：`completed`/`cancelled` 计划不可修改，执行字段（`completed_at`/`executed_by`/`remarks`）仅由执行动作写入。
  - 提供今日待执行、今日已完成、逾期未执行统计（`GET /api/stats/feeding-summary`）；今日已完成按实际 `completed_at` 计算。
  - 计划状态变化（创建/修改/执行/取消）均写入 `audit_logs`，并记录操作者。
- **事务**：预约确认、入住、离店、房位占用变化，以及喂养计划的状态更新与执行写入均在一个数据库事务内完成，避免重复完成与状态冲突。
- **软删除与审计**：所有业务表使用 `deleted_at` 软删除，预约与护理历史长期保留；预约与喂养计划的状态变化均写入 `audit_logs` 并记录操作者。
- **自动迁移**：启动时按版本号顺序应用幂等迁移步骤（`CREATE ... IF NOT EXISTS`），并在 `schema_migrations` 记录已应用版本；对已存在的迭代一数据库会自动补建 `feeding_plans` 表，不重建既有对象。
- **请求日志**：每条请求输出一条 JSON 结构化日志（method/path/status/duration_ms/request_id/remote）。

## curl 示例

> 以下示例假设服务运行在 `http://localhost:8116`。

```bash
# 健康检查
curl -s http://localhost:8116/healthz

# 新增客户
curl -s -X POST http://localhost:8116/api/customers \
  -H 'Content-Type: application/json' \
  -d '{"name":"李雷","phone":"13500135000"}'

# 新增宠物（customer_id 替换为上一步返回的 id）
curl -s -X POST http://localhost:8116/api/pets \
  -H 'Content-Type: application/json' \
  -d '{"customer_id":"<CUST_ID>","name":"旺财","species":"dog","breed":"中华田园犬"}'

# 查询房型（首次启动已内置示例数据）
curl -s 'http://localhost:8116/api/room-types?page=1&size=10'

# 查询某房型下的房位
curl -s 'http://localhost:8116/api/rooms?room_type_id=<RT_ID>'

# 创建预约（可指定 room_id）
curl -s -X POST http://localhost:8116/api/reservations \
  -H 'Content-Type: application/json' \
  -d '{
    "customer_id":"<CUST_ID>","pet_id":"<PET_ID>","room_type_id":"<RT_ID>","room_id":"<ROOM_ID>",
    "check_in_date":"2026-09-01","check_out_date":"2026-09-05","operator":"front-desk"
  }'

# 预约列表组合筛选 + 排序
curl -s 'http://localhost:8116/api/reservations?customer_id=<CUST_ID>&status=pending&sort=created_at:desc'

# 确认预约
curl -s -X POST http://localhost:8116/api/reservations/<RES_ID>/confirm \
  -H 'Content-Type: application/json' -d '{"operator":"manager"}'

# 确认入住（分配房位、经办人）
curl -s -X POST http://localhost:8116/api/reservations/<RES_ID>/check-in \
  -H 'Content-Type: application/json' \
  -d '{"room_id":"<ROOM_ID>","handler":"护理员A","operator":"manager"}'

# 登记护理记录（喂食）
curl -s -X POST http://localhost:8116/api/reservations/<RES_ID>/care-records \
  -H 'Content-Type: application/json' \
  -d '{"type":"feeding","content":"干粮50g","recorded_by":"护理员A","recorded_at":"2026-09-01T08:00:00Z"}'

# 登记用药（内容为空会被拒绝）
curl -s -X POST http://localhost:8116/api/reservations/<RES_ID>/care-records \
  -H 'Content-Type: application/json' \
  -d '{"type":"medication","content":"","recorded_by":"护理员A","recorded_at":"2026-09-01T09:00:00Z"}'

# —— 喂养计划（迭代二，预约需已确认或已入住）——

# 创建每日喂养计划
curl -s -X POST http://localhost:8116/api/reservations/<RES_ID>/feeding-plans \
  -H 'Content-Type: application/json' \
  -d '{
    "execution_date":"2026-09-01","time_slot":"08:00","food_name":"干粮","amount":"50g",
    "assignee":"护理员A","operator":"desk"
  }'

# 计划详情
curl -s http://localhost:8116/api/feeding-plans/<PLAN_ID>

# 修改计划（仅待执行状态可改；已完成/已取消不可改）
curl -s -X PUT http://localhost:8116/api/feeding-plans/<PLAN_ID> \
  -H 'Content-Type: application/json' \
  -d '{"execution_date":"2026-09-01","time_slot":"09:00","food_name":"湿粮","amount":"30g","assignee":"护理员B","operator":"desk"}'

# 执行计划（记录 completed_at/executed_by/remarks，同一计划只能完成一次）
curl -s -X POST http://localhost:8116/api/feeding-plans/<PLAN_ID>/execute \
  -H 'Content-Type: application/json' \
  -d '{"executed_by":"护理员A","remarks":"全部吃完","operator":"mgr"}'

# 执行时间不得早于计划日期（如下例早于计划日会被拒绝）
curl -s -X POST http://localhost:8116/api/feeding-plans/<PLAN_ID>/execute \
  -H 'Content-Type: application/json' \
  -d '{"executed_by":"护理员A","completed_at":"2026-08-31T08:00:00Z"}'

# 取消计划
curl -s -X POST http://localhost:8116/api/feeding-plans/<PLAN_ID>/cancel \
  -H 'Content-Type: application/json' -d '{"reason":"改喂","operator":"desk"}'

# 按预约查看计划
curl -s 'http://localhost:8116/api/reservations/<RES_ID>/feeding-plans?page=1&size=20'

# 分页查询喂养计划（支持 status / execution_date / assignee / overdue）
curl -s 'http://localhost:8116/api/feeding-plans?status=pending&execution_date=2026-09-01&page=1&size=20'
curl -s 'http://localhost:8116/api/feeding-plans?overdue=true&page=1&size=20'

# 喂养计划统计：今日待执行 / 今日已完成 / 逾期未执行
curl -s http://localhost:8116/api/stats/feeding-summary

# 喂养计划状态变化审计
curl -s 'http://localhost:8116/api/audit-logs?entity_type=feeding_plan&entity_id=<PLAN_ID>'

# 离店（必须补全健康备注）
curl -s -X POST http://localhost:8116/api/reservations/<RES_ID>/check-out \
  -H 'Content-Type: application/json' \
  -d '{"health_notes":"一切正常","operator":"manager"}'

# 取消预约（必须填写原因）
curl -s -X POST http://localhost:8116/api/reservations/<RES_ID>/cancel \
  -H 'Content-Type: application/json' -d '{"reason":"主人改期","operator":"manager"}'

# 统计接口
curl -s http://localhost:8116/api/stats/today-check-ins
curl -s http://localhost:8116/api/stats/today-check-outs
curl -s http://localhost:8116/api/stats/in-store
curl -s 'http://localhost:8116/api/stats/room-utilization?days=7'

# 审计日志
curl -s 'http://localhost:8116/api/audit-logs?entity_type=reservation&entity_id=<RES_ID>'

# 归档（软删除）
curl -s -X DELETE http://localhost:8116/api/customers/<CUST_ID>
```

## Docker

### 生产多阶段镜像（`Dockerfile`）

构建时按目标架构编译静态二进制（`CGO_ENABLED=0`，纯 Go SQLite 驱动），运行于 alpine：

```bash
# 双平台构建并推送
docker buildx build --platform linux/amd64,linux/arm64 -t pet-boarding-api .

# 单平台构建
docker build --platform linux/amd64 -t pet-boarding-api .
docker build --platform linux/arm64 -t pet-boarding-api .

# 运行：端口映射 8116 + 数据卷 /data
docker run -d --name pet-boarding \
  -p 8116:8116 \
  -v pet-boarding-data:/data \
  pet-boarding-api
```

- 容器通过 `EXPOSE 8116` 暴露端口；SQLite 文件写入可挂载的 `/data` 目录。
- 不复制本机二进制，所有编译在 Dockerfile 的 `RUN` 中按目标架构完成。

### 评测镜像（`benzhi.Dockerfile` + `build_benzhi_docker.sh`）

保留完整 Go 工具链，供评测时在容器内改代码/编译/测试：

```bash
./build_benzhi_docker.sh pet-boarding linux/amd64
./build_benzhi_docker.sh pet-boarding linux/arm64
docker run -it pet-boarding:latest
# 容器内：go build ./...  /  go test ./...  /  PORT=8116 DB_PATH=/tmp/p.db go run .
```

详见 `BENZHI_README.md`。
