-- 太行二开：评审会（设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §6、§15）
--
-- 评审会在画布上是一个普通的文本模型（taihang_council）：选它再点生成就开会。会的全过程
-- （每一轮的机检、每位评审的裁决、修改员的新稿）都落在这张表里，界面的评审抽屉与闸门都读它。
-- +goose Up

create table council_run (
    id            bigint        primary key,
    workspace_id  bigint        not null,
    -- 一个生成任务只开一场会：任务重试、消息重放都落回同一行，开完的会不会再花一次钱。
    generation_id bigint        not null,
    status        varchar(16)   not null,
    -- 结论：READY = 评审全部通过且机检无错；BLOCKED = 轮数用完或修改员没改动仍有必改项。只有 done 才有。
    verdict       varchar(16),
    -- 评审规则的版本（角色指令、清单、机检规则任一处改了就加一）：事后能说清「按哪一版规矩评的」。
    version       int           not null,
    -- 开会那一刻的配置（模型、轮数、评审角色、并行度、机检严重度）：之后改设置不影响已经开始的会。
    config        jsonb         not null,
    -- 开会时拼好的输入（上游文本 + 自身提示词，去掉指令行）：既是第 1 轮的待评方案，也是评审的「需求单」。
    input         text          not null default '',
    rounds        jsonb         not null default '[]'::jsonb,
    -- 到目前为止最好的方案：READY 时是通过评审的那一版；BLOCKED 时是最后一版修改稿。
    final_text    text          not null default '',
    final_hash    varchar(64),
    lint          jsonb         not null default '{}'::jsonb,
    note          varchar(64),
    error         varchar(1024),
    started_at    timestamptz   not null default now(),
    updated_at    timestamptz   not null default now(),
    finished_at   timestamptz,
    constraint uk_council_generation unique (generation_id),
    constraint ck_council_status  check (status in ('running','done','failed','cancelled')),
    constraint ck_council_verdict check (verdict is null or verdict in ('READY','BLOCKED')),
    constraint ck_council_done    check ((status = 'done') = (verdict is not null))
);
create index idx_council_workspace on council_run (workspace_id, started_at desc);
-- 闸门问「这段提示词评审过吗」时按工作区找最近通过的会。
create index idx_council_ready on council_run (workspace_id, finished_at desc) where verdict = 'READY';
-- 每分钟一次的孤儿扫描只看进行中的：它们永远是极少数，索引只收这一小撮。
create index idx_council_running on council_run (updated_at) where status = 'running';

-- +goose Down
drop table if exists council_run;
