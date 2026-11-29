-- 太行二开：付费闸门（设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §3、§5）
--
-- 版本号用 09xxx：上游以后还会往 000xx 里加迁移，号段分开才不会撞号；
-- 与此配套，migrate.Up 带 goose.WithAllowMissing，让已经升到 09001 的库还能补上上游新增的低版本迁移。
-- +goose Up

-- ① 新状态 awaiting_approval（等待人工批准）。
-- 状态词 17 个字符，原列 varchar(16) 放不下，先加宽。
-- 加宽 varchar 只改元数据，不重写表、不重建索引；库里没有任何视图依赖这一列。
alter table generation alter column status type varchar(24);
alter table generation drop constraint ck_generation_status;
alter table generation add constraint ck_generation_status
    check (status in ('queued','running','success','failed','cancelled','awaiting_approval'));

-- ② 内容哈希：同一工作区里，同一内容在「等待批准 / 排队 / 运行」中只能有一份。
-- 并发受理靠这条唯一索引裁决，不靠"先查再插"。只有经过闸门的任务才带哈希（免批准的通道为 NULL，行为与上游一致）。
alter table generation add column content_hash varchar(64);
create unique index uk_generation_content_live on generation (workspace_id, content_hash)
    where content_hash is not null and status in ('awaiting_approval','queued','running');
-- 「这个内容以前成功过吗」的查询。
create index idx_generation_content on generation (workspace_id, content_hash)
    where content_hash is not null;
-- 待批准列表。
create index idx_generation_awaiting on generation (workspace_id, created_at desc)
    where status = 'awaiting_approval';

-- ③ 闸门记录：一条受闸门管辖的任务一行，决定（批准 / 驳回 / 过期）与审计信息都在这里。
-- 钱一律用「分」的整数：金额参与相加与比较，浮点会让预算判定出现 0.01 的漂移。
create table gate_record (
    generation_id    bigint        primary key,
    workspace_id     bigint        not null,
    content_hash     varchar(64)   not null,
    model_code       varchar(64)   not null,
    operation_code   varchar(64)   not null,
    result_type      varchar(16)   not null,
    est_fen          bigint        not null default 0,
    -- 受理那一刻拼好的完整提示词（上游文本 + 自身 prompt + 素材词）。批准看的就是这一份，
    -- 之后任务快照不会再变，所以这里只是给人看的副本，不参与提交。
    effective_prompt text          not null default '',
    inputs_brief     jsonb         not null default '[]'::jsonb,
    -- 机检结果 {"errors":[...],"warnings":[...]}；评审会结论。M3 之前为空。
    lint             jsonb         not null default '{}'::jsonb,
    -- 受理那一刻策略是否要求过评审会（记下来：事后改策略不改变这一条的批准条件）。
    require_council  boolean       not null default false,
    council_run_id   bigint,
    council_verdict  varchar(16),
    -- 同内容以前成功过的任务（批准时提示"可能是在重复花钱"）。
    prev_success_id  bigint,
    requested_by     bigint        not null default 0,
    requested_at     timestamptz   not null default now(),
    expires_at       timestamptz   not null,
    decision         varchar(16),
    decided_at       timestamptz,
    decided_by       bigint,
    -- 批准时对「机检有错 / 没过评审会」的明确放行项，如 ["lint","council"]。
    overrides        jsonb         not null default '[]'::jsonb,
    note             varchar(1024),
    -- 第一次向上游提交的时间（执行器在提交前登记），用来核对「只付一次」。
    submitted_at     timestamptz,
    constraint ck_gate_decision check (decision is null or decision in ('approved','rejected','expired')),
    constraint ck_gate_decided  check ((decision is null) = (decided_at is null)),
    constraint ck_gate_est      check (est_fen >= 0)
);
create index idx_gate_pending on gate_record (workspace_id, requested_at desc) where decision is null;
create index idx_gate_decided on gate_record (workspace_id, decided_at desc) where decision is not null;
create index idx_gate_expiry  on gate_record (expires_at) where decision is null;

-- ④ 模型级策略。approve：NULL = 按默认（视频要批准）、true = 一定要批准、false = 免批准（免费通道）。
create table gate_model_policy (
    model_code       varchar(64)  primary key,
    approve          boolean,
    fen_per_unit     bigint       not null default 0,
    require_council  boolean      not null default false,
    updated_at       timestamptz  not null default now(),
    constraint ck_gate_policy_fen check (fen_per_unit >= 0)
);

-- +goose Down
drop table if exists gate_model_policy;
drop table if exists gate_record;
drop index if exists idx_generation_awaiting;
drop index if exists idx_generation_content;
drop index if exists uk_generation_content_live;
alter table generation drop column if exists content_hash;
-- 回滚前先把还在等批准的任务判为已取消，否则旧的五态约束加不回去。
update generation
   set status = 'cancelled', error_code = 'cancelled_by_user',
       error_message = '付费闸门已卸载，等待批准的任务被取消', finished_at = now(), updated_at = now()
 where status = 'awaiting_approval';
alter table generation drop constraint ck_generation_status;
alter table generation add constraint ck_generation_status
    check (status in ('queued','running','success','failed','cancelled'));
alter table generation alter column status type varchar(16);
