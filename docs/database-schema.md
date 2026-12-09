# 数据库表结构

本文档由 `tools/dbdoc` 连接数据库生成，schema 变更后重新生成（v2.0.0 已移除垂直业务域 CRM / 公众号 / Visibility，保留核心平台与横向引擎表结构；完整 v2.0.0 9-Schema DDL 见 `microservices/services/monitor/migrations/`）。

## 目录

- **身份与权限**（11）：`departments` `menu_permissions` `menus` `permissions` `role_data_scope_departments` `role_permissions` `roles` `sys_posts` `sys_user_posts` `user_roles` `users`
- **认证与安全**（5）：`console_routes` `console_sessions` `oauth_bindings` `password_history` `totp_recovery_codes`
- **多租户**（2）：`tenant_packages` `tenants`
- **系统运营**（10）：`dict_items` `dict_types` `error_codes` `notices` `scheduled_job_logs` `scheduled_jobs` `sms_channels` `sms_logs` `sms_templates` `system_settings`
- **审计日志**（3）：`audit_logs` `login_logs` `operation_logs`
- **文件服务**（1）：`files`
- **审批流（BPM）**（5）：`bpm_cc_record` `bpm_process_definition` `bpm_process_instance` `bpm_process_log` `bpm_task`
- **迁移框架**（2）：`goose_db_version` `schema_migrations`
- **AI（业务）**（4）：`ai_conversations` `ai_document_chunks` `ai_documents` `ai_messages`
- **IM（业务）**（11）：`im_agent_presence` `im_agent_skills` `im_conversations` `im_kb_daily_stats` `im_kb_misses` `im_messages` `im_quick_replies` `im_sensitive_words` `im_sites` `im_skill_groups` `im_visitors`
- **呼叫中心（业务）**（10）：`cc_agents` `cc_billing_accounts` `cc_call_charges` `cc_calls` `cc_contacts` `cc_qc_keywords` `cc_qc_results` `cc_rates` `cc_transcripts` `cc_webhook_logs`
- **工单（业务）**（2）：`ticket_events` `ticket_tickets`
- **通知（业务）**（3）：`notify_delivery_logs` `notify_messages` `notify_templates`

## 身份与权限

### departments

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| name | character varying(100) | 否 |  |  |
| code | character varying(50) | 是 | NULL::character varying |  |
| parent_id | bigint | 否 | 0 |  |
| leader | character varying(50) | 是 | ''::character varying |  |
| phone | character varying(20) | 是 | ''::character varying |  |
| email | character varying(100) | 是 | ''::character varying |  |
| sort | bigint | 否 | 0 |  |
| status | smallint | 否 | 1 |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| tenant_id | bigint | 否 | 1 |  |
| leader_user_id | bigint | 否 | 0 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (parent_id)`
- `btree (tenant_id, code) [UNIQUE]`
- `btree (tenant_id)`

### menu_permissions

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| menu_id | bigint | 否 |  |  |
| permission_id | bigint | 否 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (permission_id)`
- `btree (menu_id, permission_id) [UNIQUE]`

### menus

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| name | character varying(50) | 否 |  |  |
| title | character varying(50) | 否 |  |  |
| icon | character varying(100) | 是 | ''::character varying |  |
| path | character varying(255) | 是 | ''::character varying |  |
| component | character varying(255) | 是 | ''::character varying |  |
| parent_id | bigint | 否 | 0 |  |
| sort | bigint | 否 | 0 |  |
| status | smallint | 否 | 1 |  |
| hidden | smallint | 否 | 0 |  |
| permission | character varying(100) | 是 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (parent_id)`

### permissions

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| name | character varying(50) | 否 |  |  |
| code | character varying(100) | 否 |  |  |
| type | smallint | 否 |  |  |
| path | character varying(255) | 是 | ''::character varying |  |
| method | character varying(10) | 是 | ''::character varying |  |
| parent_id | bigint | 否 | 0 |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| description | character varying(255) | 否 | ''::character varying |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (code) [UNIQUE]`
- `btree (parent_id)`

### role_data_scope_departments

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| role_id | bigint | 否 |  |  |
| department_id | bigint | 否 |  |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (department_id)`
- `btree (role_id, department_id) [UNIQUE]`

### role_permissions

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| role_id | bigint | 否 |  |  |
| permission_id | bigint | 否 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (permission_id)`
- `btree (role_id, permission_id) [UNIQUE]`

### roles

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| name | character varying(50) | 否 |  |  |
| code | character varying(50) | 否 |  |  |
| description | character varying(255) | 是 | ''::character varying |  |
| data_scope | character varying(32) | 否 | 'self'::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| tenant_id | bigint | 否 | 1 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (data_scope)`
- `btree (tenant_id, code) [UNIQUE]`
- `btree (tenant_id)`

### sys_posts

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| tenant_id | bigint | 否 | 1 |  |
| code | character varying(64) | 否 |  |  |
| name | character varying(64) | 否 |  |  |
| sort | bigint | 否 | 0 |  |
| status | smallint | 否 | 1 |  |
| remark | character varying(500) | 是 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id)`
- `btree (tenant_id, code) [UNIQUE]`

### sys_user_posts

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 否 |  |  |
| post_id | bigint | 否 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (post_id)`
- `btree (user_id, post_id) [UNIQUE]`

### user_roles

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 否 |  |  |
| role_id | bigint | 否 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (role_id)`
- `btree (user_id, role_id) [UNIQUE]`

### users

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| username | character varying(50) | 否 |  |  |
| password | character varying(255) | 否 |  |  |
| nickname | character varying(50) | 是 | ''::character varying |  |
| email | character varying(100) | 是 | NULL::character varying |  |
| phone | character varying(20) | 是 | NULL::character varying |  |
| avatar | character varying(255) | 是 | ''::character varying |  |
| department_id | bigint | 否 | 0 |  |
| must_change_password | boolean | 否 | false |  |
| status | smallint | 否 | 1 |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| password_changed_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| totp_secret | character varying(255) | 否 | ''::character varying |  |
| totp_enabled | boolean | 否 | false |  |
| tenant_id | bigint | 否 | 1 |  |
| is_platform_admin | boolean | 否 | false |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (department_id)`
- `btree (tenant_id, email) WHERE ((email IS NOT NULL) AND ((email)::text <> ''::text)) [UNIQUE]`
- `btree (tenant_id)`
- `btree (tenant_id, phone) WHERE ((phone IS NOT NULL) AND ((phone)::text <> ''::text)) [UNIQUE]`
- `btree (tenant_id, username) [UNIQUE]`

## 认证与安全

### console_routes

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| route_key | character varying(64) | 否 |  |  |
| path | character varying(255) | 否 |  |  |
| name | character varying(128) | 否 |  |  |
| component_key | character varying(128) | 否 |  |  |
| redirect | character varying(255) | 是 | ''::character varying |  |
| parent_key | character varying(64) | 是 | ''::character varying |  |
| sort_order | bigint | 是 | 1000 |  |
| hidden | boolean | 是 | false |  |
| public | boolean | 是 | false |  |
| enabled | boolean | 是 | true |  |
| permissions_json | jsonb | 是 |  |  |
| roles_json | jsonb | 是 |  |  |
| meta_json | jsonb | 是 |  |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (route_key)`

**索引**

- `btree (enabled)`
- `btree (name) [UNIQUE]`
- `btree (parent_key)`
- `btree (path) [UNIQUE]`
- `btree (sort_order)`

### console_sessions

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| session_id | character varying(64) | 否 |  |  |
| username | character varying(128) | 否 |  |  |
| issued_at | timestamp(3) with time zone | 否 |  |  |
| expires_at | timestamp(3) with time zone | 否 |  |  |
| revoked_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| last_seen_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| client_ip_hash | character varying(64) | 是 | ''::character varying |  |
| user_agent_hash | character varying(64) | 是 | ''::character varying |  |
| user_agent_preview | character varying(255) | 是 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 否 |  |  |

**键与约束**

- `PRIMARY KEY (session_id)`

**索引**

- `btree (expires_at)`
- `btree (issued_at)`
- `btree (revoked_at)`
- `btree (username)`

### oauth_bindings

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 否 |  |  |
| provider | character varying(50) | 否 |  |  |
| provider_user_id | character varying(100) | 否 |  |  |
| access_token | character varying(255) | 是 | ''::character varying |  |
| refresh_token | character varying(255) | 是 | ''::character varying |  |
| expires_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (user_id)`
- `btree (provider, provider_user_id) [UNIQUE]`
- `btree (user_id, provider) [UNIQUE]`

### password_history

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 否 |  |  |
| password_hash | character varying(255) | 否 |  |  |
| changed_at | timestamp(3) with time zone | 否 |  |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (user_id, changed_at)`
- `btree (user_id)`

### totp_recovery_codes

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 否 |  |  |
| code_hash | character varying(255) | 否 |  |  |
| used_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE`
- `PRIMARY KEY (id)`

**索引**

- `btree (user_id)`
- `btree (user_id, used_at)`

## 多租户

### tenant_packages

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| name | character varying(128) | 否 |  |  |
| permission_codes | jsonb | 否 | '[]'::jsonb |  |
| status | smallint | 否 | 1 |  |
| remark | character varying(255) | 否 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (name) [UNIQUE]`

### tenants

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| code | character varying(64) | 否 |  |  |
| name | character varying(128) | 否 |  |  |
| status | smallint | 否 | 1 |  |
| plan | character varying(64) | 否 | 'free'::character varying |  |
| max_users | bigint | 否 | 0 |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| package_id | bigint | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (code) [UNIQUE]`
- `btree (package_id)`

## 系统运营

### dict_items

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| dict_type_id | bigint | 否 |  |  |
| label | character varying(100) | 否 |  |  |
| value | character varying(100) | 否 |  |  |
| sort | bigint | 是 | 0 |  |
| status | smallint | 是 | 1 |  |
| remark | character varying(255) | 是 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (dict_type_id)`

### dict_types

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| name | character varying(100) | 否 |  |  |
| code | character varying(100) | 否 |  |  |
| description | character varying(255) | 是 | ''::character varying |  |
| status | smallint | 是 | 1 |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (code) [UNIQUE]`

### error_codes

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| code | character varying(128) | 否 |  |  |
| message | character varying(512) | 否 |  |  |
| memo | character varying(255) | 是 | ''::character varying |  |
| scope | character varying(64) | 否 | 'global'::character varying |  |
| status | smallint | 是 | 1 |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (code) [UNIQUE]`

### notices

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| title | character varying(200) | 否 |  |  |
| content | text | 否 |  |  |
| type | smallint | 是 | 1 |  |
| status | smallint | 是 | 1 |  |
| creator_id | bigint | 是 |  |  |
| creator | character varying(50) | 是 | ''::character varying |  |
| start_time | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| end_time | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| tenant_id | bigint | 否 | 1 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (creator_id)`
- `btree (tenant_id)`

### scheduled_job_logs

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| job_id | bigint | 否 |  |  |
| job_name | character varying(100) | 否 |  |  |
| status | smallint | 是 | 1 |  |
| message | text | 是 |  |  |
| duration | bigint | 是 | 0 |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (created_at)`
- `btree (job_id, created_at DESC)`

### scheduled_jobs

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| name | character varying(100) | 否 |  |  |
| group_name | character varying(50) | 是 | 'default'::character varying |  |
| cron_expression | character varying(50) | 否 |  |  |
| invoke_target | character varying(255) | 否 |  |  |
| description | character varying(500) | 是 | ''::character varying |  |
| status | smallint | 是 | 1 |  |
| concurrent | smallint | 是 | 0 |  |
| last_run_time | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| next_run_time | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (name) [UNIQUE]`

### sms_channels

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| tenant_id | bigint | 否 | 1 |  |
| name | character varying(100) | 否 |  |  |
| provider | character varying(32) | 否 |  |  |
| config | json | 是 |  |  |
| status | smallint | 否 | 1 |  |
| remark | character varying(255) | 否 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id)`

### sms_logs

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| tenant_id | bigint | 否 | 1 |  |
| mobile | character varying(32) | 否 | ''::character varying |  |
| template_code | character varying(100) | 否 | ''::character varying |  |
| content | text | 否 | ''::text |  |
| params | json | 是 |  |  |
| channel_id | bigint | 否 | 0 |  |
| channel_name | character varying(100) | 否 | ''::character varying |  |
| provider | character varying(32) | 否 | ''::character varying |  |
| status | character varying(16) | 否 | 'sending'::character varying |  |
| provider_msg_id | character varying(128) | 否 | ''::character varying |  |
| error | character varying(512) | 否 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (mobile)`
- `btree (status)`
- `btree (template_code)`
- `btree (tenant_id)`

### sms_templates

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| tenant_id | bigint | 否 | 1 |  |
| code | character varying(100) | 否 |  |  |
| name | character varying(100) | 否 |  |  |
| channel_id | bigint | 否 | 0 |  |
| content | text | 否 | ''::text |  |
| type | smallint | 否 | 1 |  |
| provider_template_id | character varying(100) | 否 | ''::character varying |  |
| status | smallint | 否 | 1 |  |
| remark | character varying(255) | 否 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (channel_id)`
- `btree (tenant_id, code) [UNIQUE]`

### system_settings

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| setting_key | character varying(128) | 否 |  |  |
| value_json | jsonb | 是 |  |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `PRIMARY KEY (setting_key)`

**索引**

- `btree (updated_at)`

## 审计日志

### audit_logs

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| actor_type | character varying(64) | 是 | 'operator'::character varying |  |
| actor_id | character varying(128) | 是 | 'web-console'::character varying |  |
| action | character varying(128) | 否 |  |  |
| target_type | character varying(64) | 否 |  |  |
| target_id | character varying(128) | 否 |  |  |
| before_json | jsonb | 是 |  |  |
| after_json | jsonb | 是 |  |  |
| summary | text | 是 |  |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| tenant_id | bigint | 否 | 1 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (action)`
- `btree (created_at)`
- `btree (target_type, target_id, created_at DESC)`
- `btree (target_id)`
- `btree (tenant_id, created_at DESC)`

### login_logs

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 是 |  |  |
| username | character varying(50) | 是 | ''::character varying |  |
| login_type | smallint | 是 | 1 |  |
| status | smallint | 是 | 1 |  |
| ip | character varying(45) | 是 | ''::character varying |  |
| location | character varying(100) | 是 | ''::character varying |  |
| device | character varying(100) | 是 | ''::character varying |  |
| os | character varying(50) | 是 | ''::character varying |  |
| browser | character varying(100) | 是 | ''::character varying |  |
| user_agent | character varying(500) | 是 | ''::character varying |  |
| message | character varying(255) | 是 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| tenant_id | bigint | 否 | 1 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (created_at)`
- `btree (ip, created_at) WHERE (status = 0)`
- `btree (username, created_at) WHERE (status = 0)`
- `btree (tenant_id, created_at DESC)`
- `btree (user_id, created_at DESC)`

### operation_logs

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 是 |  |  |
| username | character varying(50) | 是 | ''::character varying |  |
| actor_type | character varying(64) | 是 | 'operator'::character varying |  |
| actor_id | character varying(128) | 是 | 'web-console'::character varying |  |
| request_id | character varying(64) | 是 | ''::character varying |  |
| module | character varying(50) | 是 | ''::character varying |  |
| action | character varying(50) | 是 | ''::character varying |  |
| method | character varying(10) | 是 | ''::character varying |  |
| path | character varying(255) | 是 | ''::character varying |  |
| query | character varying(1024) | 是 | ''::character varying |  |
| request_body | text | 是 |  |  |
| response_body | text | 是 |  |  |
| status | bigint | 是 | 0 |  |
| ip | character varying(45) | 是 | ''::character varying |  |
| user_agent | character varying(500) | 是 | ''::character varying |  |
| latency | bigint | 是 | 0 |  |
| error_msg | character varying(1024) | 是 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| tenant_id | bigint | 否 | 1 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (created_at)`
- `btree (request_id)`
- `btree (tenant_id, created_at DESC)`
- `btree (user_id, created_at DESC)`

## 文件服务

### files

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 是 |  |  |
| file_name | character varying(255) | 否 |  |  |
| file_path | character varying(500) | 否 |  |  |
| file_size | bigint | 否 | 0 |  |
| file_type | character varying(50) | 是 | ''::character varying |  |
| mime_type | character varying(100) | 是 | ''::character varying |  |
| extension | character varying(20) | 是 | ''::character varying |  |
| storage_type | character varying(20) | 是 | 'local'::character varying |  |
| url | character varying(500) | 是 | ''::character varying |  |
| hash | character varying(64) | 是 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| image_width | integer | 否 | 0 |  |
| image_height | integer | 否 | 0 |  |
| thumbnail_path | character varying(500) | 是 | ''::character varying |  |
| thumbnail_url | character varying(500) | 是 | ''::character varying |  |
| thumbnail_width | integer | 否 | 0 |  |
| thumbnail_height | integer | 否 | 0 |  |
| tenant_id | bigint | 否 | 1 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (hash)`
- `btree (tenant_id, created_at DESC)`
- `btree (tenant_id, user_id)`
- `btree (user_id)`

## 审批流（BPM）

### bpm_cc_record

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('bpm_cc_record_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| instance_id | bigint | 否 |  |  |
| node_id | character varying(64) | 否 |  |  |
| user_id | bigint | 否 |  |  |
| read_at | timestamp with time zone | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| node_name | character varying(128) | 否 | ''::character varying |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (instance_id)`
- `btree (tenant_id, user_id)`

### bpm_process_definition

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('bpm_process_definition_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| key | character varying(64) | 否 |  |  |
| version | bigint | 否 | 1 |  |
| name | character varying(128) | 否 |  |  |
| status | character varying(16) | 否 | 'draft'::character varying |  |
| node_tree | jsonb | 否 |  |  |
| form_schema | jsonb | 是 |  |  |
| biz_type | character varying(32) | 是 |  |  |
| remark | character varying(256) | 是 |  |  |
| created_by | bigint | 否 | 0 |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (biz_type)`
- `btree (status)`
- `btree (tenant_id)`
- `btree (tenant_id, key, version) [UNIQUE]`

### bpm_process_instance

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('bpm_process_instance_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| definition_id | bigint | 否 |  |  |
| definition_key | character varying(64) | 否 |  |  |
| title | character varying(256) | 否 |  |  |
| biz_type | character varying(32) | 否 |  |  |
| biz_id | character varying(64) | 否 |  |  |
| status | character varying(16) | 否 | 'running'::character varying |  |
| current_node_id | character varying(64) | 是 |  |  |
| form_snapshot | jsonb | 否 |  |  |
| variables | jsonb | 是 |  |  |
| initiator_id | bigint | 否 |  |  |
| initiator_dept | bigint | 否 | 0 |  |
| finished_at | timestamp with time zone | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (definition_key)`
- `btree (tenant_id, initiator_id, status)`
- `btree (tenant_id, status)`
- `btree (tenant_id, biz_type, biz_id) WHERE ((status)::text = 'running'::text) [UNIQUE]`

### bpm_process_log

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('bpm_process_log_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| instance_id | bigint | 否 |  |  |
| node_id | character varying(64) | 是 |  |  |
| task_id | bigint | 否 | 0 |  |
| action | character varying(32) | 否 |  |  |
| operator_id | bigint | 否 | 0 |  |
| detail | jsonb | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id)`
- `btree (instance_id, created_at)`

### bpm_task

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('bpm_task_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| instance_id | bigint | 否 |  |  |
| node_id | character varying(64) | 否 |  |  |
| node_name | character varying(128) | 否 |  |  |
| round | bigint | 否 | 1 |  |
| assignee_id | bigint | 否 |  |  |
| origin_assignee | bigint | 否 | 0 |  |
| multi_mode | character varying(8) | 否 | 'OR'::character varying |  |
| seq_order | bigint | 否 | 0 |  |
| status | character varying(16) | 否 | 'pending'::character varying |  |
| comment | character varying(512) | 是 |  |  |
| timeout_at | timestamp with time zone | 是 |  |  |
| reminded_at | timestamp with time zone | 是 |  |  |
| acted_at | timestamp with time zone | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (origin_assignee)`
- `btree (instance_id, node_id, round)`
- `btree (tenant_id, assignee_id, status)`

## 迁移框架

### goose_db_version

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | integer | 否 | IDENTITY |  |
| version_id | bigint | 否 |  |  |
| is_applied | boolean | 否 |  |  |
| tstamp | timestamp without time zone | 否 | now() |  |

**键与约束**

- `PRIMARY KEY (id)`

### schema_migrations

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| version | character varying(255) | 否 |  |  |
| checksum | character varying(64) | 是 | ''::character varying |  |
| applied_at | timestamp with time zone | 否 | CURRENT_TIMESTAMP |  |

**键与约束**

- `PRIMARY KEY (version)`

## AI（业务）

### ai_conversations

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| user_id | bigint | 否 | 0 |  |
| title | character varying(200) | 是 | ''::character varying |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| tenant_id | bigint | 否 | 1 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id, user_id, updated_at DESC)`

### ai_document_chunks

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| document_id | bigint | 否 |  |  |
| chunk_index | integer | 否 | 0 |  |
| content | text | 是 |  |  |
| embedding | vector | 是 |  |  |

**键与约束**

- `FOREIGN KEY (document_id) REFERENCES ai_documents(id) ON DELETE CASCADE`
- `PRIMARY KEY (id)`

**索引**

- `btree (document_id)`

### ai_documents

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| title | character varying(200) | 是 | ''::character varying |  |
| content | text | 是 |  |  |
| uploader_id | bigint | 否 | 0 |  |
| chunk_count | integer | 否 | 0 |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| updated_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |
| tenant_id | bigint | 否 | 1 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id)`

### ai_messages

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | IDENTITY |  |
| conversation_id | bigint | 否 |  |  |
| role | character varying(20) | 否 | ''::character varying |  |
| content | text | 是 |  |  |
| created_at | timestamp(3) with time zone | 是 | NULL::timestamp with time zone |  |

**键与约束**

- `FOREIGN KEY (conversation_id) REFERENCES ai_conversations(id) ON DELETE CASCADE`
- `PRIMARY KEY (id)`

**索引**

- `btree (conversation_id, id)`

## IM（业务）

### im_agent_presence

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| agent_user_id | bigint | 否 | nextval('im_agent_presence_agent_user_id_seq'::regclass) |  |
| status | character varying(16) | 否 | 'offline'::character varying |  |
| display_name | character varying(128) | 是 |  |  |
| last_seen_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (agent_user_id)`

**索引**

- `btree (status)`

### im_agent_skills

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_agent_skills_id_seq'::regclass) |  |
| agent_user_id | bigint | 否 |  |  |
| skill_group_id | bigint | 否 |  |  |
| max_concurrent | bigint | 否 | 5 |  |
| status | smallint | 是 | 1 |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (agent_user_id)`
- `btree (skill_group_id)`
- `btree (agent_user_id, skill_group_id) [UNIQUE]`

### im_conversations

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_conversations_id_seq'::regclass) |  |
| public_id | uuid | 否 |  |  |
| tenant_id | bigint | 否 | 1 |  |
| site_id | bigint | 否 |  |  |
| channel | character varying(32) | 否 | 'h5'::character varying |  |
| visitor_id | bigint | 否 |  |  |
| agent_user_id | bigint | 是 |  |  |
| skill_group_id | bigint | 是 |  |  |
| status | character varying(32) | 否 | 'queued'::character varying |  |
| context | text | 是 |  |  |
| close_reason | character varying(64) | 是 |  |  |
| summary | text | 是 |  |  |
| queued_at | timestamp with time zone | 是 |  |  |
| assigned_at | timestamp with time zone | 是 |  |  |
| closed_at | timestamp with time zone | 是 |  |  |
| last_message_at | timestamp with time zone | 是 |  |  |
| last_message_preview | character varying(256) | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |
| agent_last_read_seq | bigint | 否 | 0 |  |
| visitor_last_read_seq | bigint | 否 | 0 |  |
| rating_score | smallint | 是 |  |  |
| rating_comment | character varying(512) | 是 |  |  |
| rated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (agent_user_id, status)`
- `btree (closed_at) WHERE ((status)::text = 'closed'::text)`
- `btree (public_id) [UNIQUE]`
- `btree (site_id)`
- `btree (skill_group_id)`
- `btree (visitor_id)`
- `btree (tenant_id, status, last_message_at DESC NULLS LAST)`

### im_kb_daily_stats

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_kb_daily_stats_id_seq'::regclass) |  |
| tenant_id | bigint | 否 |  |  |
| day | character varying(10) | 否 |  |  |
| hits | bigint | 否 | 0 |  |
| misses | bigint | 否 | 0 |  |
| vector_hits | bigint | 否 | 0 |  |
| keyword_hits | bigint | 否 | 0 |  |
| vector_errors | bigint | 否 | 0 |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id, day) [UNIQUE]`

### im_kb_misses

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_kb_misses_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| site_id | bigint | 否 | 0 |  |
| conversation_public_id | character varying(64) | 是 |  |  |
| visitor_id | bigint | 否 | 0 |  |
| question | text | 否 |  |  |
| status | character varying(16) | 否 | 'open'::character varying |  |
| note | text | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (conversation_public_id)`
- `btree (site_id)`
- `btree (status)`
- `btree (tenant_id)`
- `btree (visitor_id)`

### im_messages

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_messages_id_seq'::regclass) |  |
| conversation_id | bigint | 否 |  |  |
| client_msg_id | character varying(64) | 是 |  |  |
| sender_type | character varying(16) | 否 |  |  |
| sender_id | bigint | 是 |  |  |
| msg_type | character varying(32) | 否 | 'text'::character varying |  |
| content | text | 否 |  |  |
| seq | bigint | 否 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (conversation_id, client_msg_id) WHERE (client_msg_id IS NOT NULL)`
- `btree (conversation_id, seq) [UNIQUE]`

### im_quick_replies

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_quick_replies_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| title | character varying(64) | 否 |  |  |
| content | text | 否 |  |  |
| sort | bigint | 否 | 0 |  |
| created_by | bigint | 否 | 0 |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id)`

### im_sensitive_words

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_sensitive_words_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| word | character varying(128) | 否 |  |  |
| action | character varying(16) | 否 | 'mask'::character varying |  |
| tag | character varying(64) | 是 |  |  |
| status | smallint | 否 | 1 |  |
| created_by | bigint | 否 | 0 |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id, word) [UNIQUE]`

### im_sites

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_sites_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| app_key | character varying(64) | 否 |  |  |
| app_secret | character varying(128) | 否 |  |  |
| name | character varying(128) | 否 |  |  |
| allowed_origins | text | 是 |  |  |
| welcome_text | text | 是 |  |  |
| status | smallint | 是 | 1 |  |
| bot_enabled | boolean | 是 | true |  |
| bot_system_prompt | text | 是 |  |  |
| default_skill_group_id | bigint | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |
| business_hours | text | 是 |  |  |
| bot_kb_enabled | boolean | 否 | true |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (app_key) [UNIQUE]`
- `btree (tenant_id)`

### im_skill_groups

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_skill_groups_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| name | character varying(128) | 否 |  |  |
| code | character varying(64) | 否 |  |  |
| strategy | character varying(32) | 否 | 'round_robin'::character varying |  |
| status | smallint | 是 | 1 |  |
| rr_cursor | bigint | 是 | 0 |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id, code) [UNIQUE]`
- `btree (tenant_id)`
- `btree (tenant_id, code) [UNIQUE]`

### im_visitors

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('im_visitors_id_seq'::regclass) |  |
| site_id | bigint | 否 |  |  |
| guest_key | character varying(64) | 否 |  |  |
| user_id | bigint | 是 |  |  |
| display_name | character varying(128) | 是 |  |  |
| meta | text | 是 |  |  |
| last_seen_at | timestamp with time zone | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| note | text | 是 |  |  |
| banned | boolean | 否 | false |  |
| phone | character varying(32) | 是 |  |  |
| email | character varying(128) | 是 |  |  |
| wechat | character varying(64) | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (site_id, guest_key) [UNIQUE]`

## 呼叫中心（业务）

### cc_agents

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_agents_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| user_id | bigint | 否 |  |  |
| extension | character varying(32) | 否 |  |  |
| display_name | character varying(64) | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id, extension) [UNIQUE]`
- `btree (tenant_id, user_id) [UNIQUE]`

### cc_billing_accounts

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_billing_accounts_id_seq'::regclass) |  |
| tenant_id | bigint | 否 |  |  |
| balance | bigint | 否 | 0 |  |
| credit_limit | bigint | 否 | 0 |  |
| status | character varying(16) | 否 | 'normal'::character varying |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id) [UNIQUE]`

### cc_call_charges

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_call_charges_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| call_id | character varying(64) | 是 |  |  |
| caller | character varying(64) | 是 |  |  |
| callee | character varying(64) | 是 |  |  |
| bill_sec | bigint | 是 |  |  |
| rate_id | bigint | 是 |  |  |
| amount | bigint | 否 |  |  |
| balance_after | bigint | 否 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (call_id) [UNIQUE]`
- `btree (created_at)`
- `btree (tenant_id)`

### cc_calls

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_calls_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| call_id | character varying(64) | 是 |  |  |
| direction | character varying(16) | 是 |  |  |
| caller | character varying(64) | 是 |  |  |
| callee | character varying(64) | 是 |  |  |
| agent_ext | character varying(32) | 是 |  |  |
| queue | character varying(64) | 是 |  |  |
| status | character varying(32) | 是 |  |  |
| hangup_cause | character varying(64) | 是 |  |  |
| duration_sec | bigint | 是 |  |  |
| recording | character varying(512) | 是 |  |  |
| started_at | timestamp with time zone | 是 |  |  |
| answered_at | timestamp with time zone | 是 |  |  |
| ended_at | timestamp with time zone | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |
| agent_user_id | bigint | 是 |  |  |
| collected_digits | character varying(64) | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (agent_ext)`
- `btree (agent_user_id)`
- `btree (call_id) [UNIQUE]`
- `btree (caller)`
- `btree (status)`
- `btree (tenant_id)`

### cc_contacts

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_contacts_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| number | character varying(64) | 否 |  |  |
| name | character varying(128) | 否 |  |  |
| remark | character varying(256) | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id, number) [UNIQUE]`

### cc_qc_keywords

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_qc_keywords_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| word | character varying(128) | 是 |  |  |
| type | character varying(16) | 是 |  |  |
| remark | character varying(256) | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id)`
- `btree (word) [UNIQUE]`

### cc_qc_results

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_qc_results_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| call_id | character varying(64) | 是 |  |  |
| score | bigint | 是 |  |  |
| hits | jsonb | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (call_id) [UNIQUE]`
- `btree (tenant_id)`

### cc_rates

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_rates_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| prefix | character varying(32) | 否 |  |  |
| name | character varying(64) | 是 |  |  |
| rate_per_min | bigint | 否 |  |  |
| billing_step | bigint | 否 | 60 |  |
| connect_fee | bigint | 否 | 0 |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id, prefix) [UNIQUE]`

### cc_transcripts

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_transcripts_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| call_id | character varying(64) | 是 |  |  |
| text | text | 是 |  |  |
| segments | jsonb | 是 |  |  |
| status | character varying(16) | 是 |  |  |
| error | character varying(512) | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (call_id) [UNIQUE]`
- `btree (tenant_id)`

### cc_webhook_logs

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('cc_webhook_logs_id_seq'::regclass) |  |
| event | character varying(64) | 是 |  |  |
| call_id | character varying(64) | 是 |  |  |
| body | text | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (call_id)`
- `btree (event)`

## 工单（业务）

### ticket_events

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('ticket_events_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| ticket_id | bigint | 否 |  |  |
| kind | character varying(32) | 否 |  |  |
| content | text | 是 |  |  |
| from_status | character varying(32) | 是 |  |  |
| to_status | character varying(32) | 是 |  |  |
| by_user_id | bigint | 否 | 0 |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (by_user_id)`
- `btree (kind)`
- `btree (tenant_id)`
- `btree (ticket_id)`

### ticket_tickets

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('ticket_tickets_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| ticket_no | character varying(32) | 否 |  |  |
| title | character varying(256) | 否 |  |  |
| description | text | 是 |  |  |
| status | character varying(32) | 否 | 'open'::character varying |  |
| priority | character varying(16) | 否 | 'normal'::character varying |  |
| source | character varying(32) | 否 | 'manual'::character varying |  |
| creator_user_id | bigint | 否 |  |  |
| assignee_user_id | bigint | 否 | 0 |  |
| customer_id | bigint | 否 | 0 |  |
| conversation_public_id | character varying(64) | 是 |  |  |
| im_visitor_id | bigint | 否 | 0 |  |
| contact_name | character varying(128) | 是 |  |  |
| contact_phone | character varying(32) | 是 |  |  |
| due_at | timestamp with time zone | 是 |  |  |
| resolved_at | timestamp with time zone | 是 |  |  |
| closed_at | timestamp with time zone | 是 |  |  |
| resolve_note | text | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (assignee_user_id)`
- `btree (contact_phone)`
- `btree (conversation_public_id)`
- `btree (creator_user_id)`
- `btree (customer_id)`
- `btree (im_visitor_id)`
- `btree (priority)`
- `btree (source)`
- `btree (status)`
- `btree (tenant_id)`
- `btree (ticket_no)`

## 通知（业务）

### notify_delivery_logs

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('notify_delivery_logs_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| user_id | bigint | 否 |  |  |
| message_id | bigint | 否 | 0 |  |
| template_code | character varying(64) | 是 |  |  |
| channel | character varying(16) | 否 |  |  |
| target | character varying(256) | 是 |  |  |
| status | character varying(16) | 否 |  |  |
| detail | character varying(512) | 是 |  |  |
| ref_type | character varying(32) | 是 |  |  |
| ref_id | character varying(64) | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (channel)`
- `btree (message_id)`
- `btree (ref_id)`
- `btree (ref_type)`
- `btree (status)`
- `btree (template_code)`
- `btree (tenant_id)`
- `btree (user_id)`

### notify_messages

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('notify_messages_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| user_id | bigint | 否 |  |  |
| template_code | character varying(64) | 是 |  |  |
| title | character varying(256) | 否 |  |  |
| content | text | 否 |  |  |
| link | character varying(512) | 是 |  |  |
| type | character varying(32) | 否 | 'notice'::character varying |  |
| ref_type | character varying(32) | 是 |  |  |
| ref_id | character varying(64) | 是 |  |  |
| read_at | timestamp with time zone | 是 |  |  |
| created_at | timestamp with time zone | 是 |  |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (ref_id)`
- `btree (ref_type)`
- `btree (template_code)`
- `btree (tenant_id)`
- `btree (type)`
- `btree (user_id)`

### notify_templates

| 列 | 类型 | 可空 | 默认值 | 说明 |
|---|---|---|---|---|
| id | bigint | 否 | nextval('notify_templates_id_seq'::regclass) |  |
| tenant_id | bigint | 否 | 1 |  |
| code | character varying(64) | 否 |  |  |
| title_tpl | character varying(256) | 否 |  |  |
| body_tpl | text | 否 |  |  |
| link_tpl | character varying(512) | 是 |  |  |
| channel | character varying(16) | 否 | 'inbox'::character varying |  |
| enabled | boolean | 否 | true |  |
| created_at | timestamp with time zone | 是 |  |  |
| updated_at | timestamp with time zone | 是 |  |  |
| channels | character varying(64) | 否 | 'inbox'::character varying |  |

**键与约束**

- `PRIMARY KEY (id)`

**索引**

- `btree (tenant_id, code) [UNIQUE]`

