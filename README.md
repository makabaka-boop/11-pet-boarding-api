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
│   ├── service_maintenance.go  # 房位维护单与重叠校验（事务）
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
| GET    | `/api/stats/today-check-ins`                  | 今日入住                 |
| GET    | `/api/stats/today-check-outs`                 | 今日离店                 |
| GET    | `/api/stats/in-store`                         | 当前在店宠物             |
| GET    | `/api/stats/room-utilization?days=7`          | 近七日房位利用率         |
| GET    | `/api/stats/today-maintenance`               | 今日维护列表             |
| GET    | `/api/stats/maintenance-summary`              | 维护统计（各状态计数+待完成+今日） |
| GET    | `/api/stats/maintenance-pending`              | 待完成维护数量           |
| POST   | `/api/room-maintenance`                       | 新增房位维护单           |
| GET    | `/api/room-maintenance`                       | 分页筛选（room_id,status,maintenance_type,assignee,date,sort） |
| GET    | `/api/room-maintenance/{id}`                  | 维护单详情               |
| PUT    | `/api/room-maintenance/{id}`                  | 修改（仅 scheduled 可改） |
| POST   | `/api/room-maintenance/{id}/start`            | 开始维护                 |
| POST   | `/api/room-maintenance/{id}/complete`         | 完成维护                 |
| POST   | `/api/room-maintenance/{id}/cancel`           | 取消维护                 |
| GET    | `/api/audit-logs`                             | 审计日志（entity_type,entity_id） |

## 业务规则说明

- **预约状态机**：`pending`（待确认）→ `confirmed`（已确认）→ `checked_in`（已入住）→ `checked_out`（已离店）；任意阶段可 `cancelled`（取消）。
- **创建预约校验**：客户与宠物须启用（active 且未归档）；宠物名称/品种非空、客户联系电话格式有效；`check_out_date > check_in_date`；同一房位在区间内不得有重叠预约；同一宠物同期只能有一笔 pending/confirmed 预约。
- **确认入住**：记录实际入住时间、房位与经办人；房位须属于所选房型且非维护中，入住时房位状态置为 `occupied`。
- **离店**：必须补全实际离店时间与健康备注；房位置回 `available`；已离店不得再变更状态。
- **取消**：必须填写原因；若处于入住中则同步释放房位。
- **护理记录**：类型为 feeding/cleaning/medication/observation；记录时间不得晚于当前时间；类型为 medication 时内容不得为空。
- **事务**：预约确认、入住、离店及房位占用变化均在一个数据库事务内完成，配合重叠检查避免重复入住与日期冲突。
- **房位维护单**：基于现有房型/房位创建维护单，字段 `room_id`、`maintenance_type`（cleaning/disinfection/repair）、`planned_start`、`planned_end`、`assignee`、`description`、`status`、`completion_notes`；状态机 `scheduled`（待开始）→ `in_progress`（进行中）→ `completed`（已完成），任意非终态可 `cancelled`（取消）。
  - 时间使用 RFC3339，`planned_end` 必须晚于 `planned_start`。
  - 维护时间段不得与该房位 `confirmed` 或 `checked_in` 预约重叠（按入住日到离店日区间判断，离店日为离店当天、房间当日可用）。
  - 开始维护：在单个事务内将维护单置 `in_progress`、房位置 `maintenance` 并写 `audit_logs`；开始前重新校验房位当前未被占用，且维护时间窗不与预约重叠。
  - 预约确认及入住分配房位时也会反向校验 `scheduled`/`in_progress` 维护安排，防止先建维护单后确认预约形成重叠。
  - 完成或取消：在事务内更新维护单、记录审计，并恢复房位 `available`；但若该房位仍有其他进行中的维护则保持 `maintenance`，且不影响未来 `scheduled` 维护安排。
  - 修改维护单仅在 `scheduled` 时允许，需重新校验重叠；`in_progress` 与终态不可改。
  - 处于维护中（房位 `status=maintenance`）的房位不能办理入住；维护开始前会重新校验与 `confirmed`/`checked_in` 预约的重叠，确保维护进行期间不与在店宠物冲突。
  - 新增今日维护列表、维护统计与待完成数量统计接口；今日维护按计划时间窗与今日是否相交筛选。
- **软删除与审计**：所有业务表使用 `deleted_at` 软删除，预约与护理历史长期保留；预约与维护单的状态变化均写入 `audit_logs` 并记录操作者。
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

# ---------- 房位维护单（迭代三） ----------

# 新增维护单（room_id 替换为已有房位；时间使用 RFC3339）
curl -s -X POST http://localhost:8116/api/room-maintenance \
  -H 'Content-Type: application/json' \
  -d '{
    "room_id":"<ROOM_ID>","maintenance_type":"disinfection",
    "planned_start":"2026-09-10T08:00:00Z","planned_end":"2026-09-10T10:00:00Z",
    "assignee":"保洁A","description":"全面消毒","operator":"manager"
  }'

# 维护单详情
curl -s http://localhost:8116/api/room-maintenance/<MAINT_ID>

# 分页筛选（按房位 + 状态 + 类型）
curl -s 'http://localhost:8116/api/room-maintenance?room_id=<ROOM_ID>&status=scheduled&maintenance_type=cleaning&sort=planned_start:asc'

# 修改维护单（仅 scheduled 可改，需重新校验重叠）
curl -s -X PUT http://localhost:8116/api/room-maintenance/<MAINT_ID> \
  -H 'Content-Type: application/json' \
  -d '{
    "room_id":"<ROOM_ID>","maintenance_type":"repair",
    "planned_start":"2026-09-10T08:00:00Z","planned_end":"2026-09-10T12:00:00Z",
    "assignee":"维修B","operator":"manager"
  }'

# 开始维护（事务：维护单 in_progress + 房位 maintenance + 审计）
curl -s -X POST http://localhost:8116/api/room-maintenance/<MAINT_ID>/start \
  -H 'Content-Type: application/json' -d '{"operator":"manager"}'

# 完成维护（事务：更新维护单 + 审计 + 恢复房位 available）
curl -s -X POST http://localhost:8116/api/room-maintenance/<MAINT_ID>/complete \
  -H 'Content-Type: application/json' \
  -d '{"completion_notes":"已完成消毒","operator":"manager"}'

# 取消维护（scheduled/in_progress 可取消；in_progress 会恢复房位）
curl -s -X POST http://localhost:8116/api/room-maintenance/<MAINT_ID>/cancel \
  -H 'Content-Type: application/json' \
  -d '{"completion_notes":"改期","operator":"manager"}'

# 今日维护列表
curl -s http://localhost:8116/api/stats/today-maintenance

# 维护统计（含各状态计数、待完成数量、今日数量）
curl -s http://localhost:8116/api/stats/maintenance-summary

# 待完成维护数量
curl -s http://localhost:8116/api/stats/maintenance-pending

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
