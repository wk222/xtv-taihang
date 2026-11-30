-- 太行二开：出片后质检与人审（缺口 A，S6 / S7）
-- +goose Up

create table qc_record (
    id                bigint        primary key,
    workspace_id      bigint        not null,
    generation_id     bigint        not null,
    output_index      int           not null default 0,
    media_id          bigint        not null default 0,
    sheet_media_id    bigint        not null default 0,
    probe_duration_ms int           not null default 0,
    probe_width       int           not null default 0,
    probe_height      int           not null default 0,
    machine_ok        boolean       not null default true,
    machine_issues    jsonb         not null default '[]'::jsonb,
    vision_score      int           not null default 0,
    vision_verdict    varchar(16)   not null default '',
    vision_summary    text          not null default '',
    vision_issues     jsonb         not null default '[]'::jsonb,
    recommended       boolean       not null default false,
    human_decision    varchar(16)   not null default 'pending',
    human_note        text          not null default '',
    decided_by        bigint,
    decided_at        timestamptz,
    created_at        timestamptz   not null default now(),
    updated_at        timestamptz   not null default now(),
    constraint uk_qc_gen_output unique (generation_id, output_index),
    constraint ck_qc_decision check (human_decision in ('pending','approved','rejected'))
);

create index idx_qc_workspace_gen on qc_record (workspace_id, generation_id, output_index);
create index idx_qc_sheet_media on qc_record (sheet_media_id) where sheet_media_id > 0;

-- 联系表是媒体对象而不是库里的 base64：质检列表接口只回元数据，图像走受保护的 /media/{id}。
alter table media_object drop constraint ck_media_purpose;
alter table media_object add constraint ck_media_purpose check (purpose in
    ('upload_reference','generation_output','render_output','script_asset',
     'banner','avatar','material_cover','export_archive',
     'director_capture','director_preview','director_asset','public_thumbnail','qc_sheet'));

-- +goose Down
alter table media_object drop constraint ck_media_purpose;
alter table media_object add constraint ck_media_purpose check (purpose in
    ('upload_reference','generation_output','render_output','script_asset',
     'banner','avatar','material_cover','export_archive',
     'director_capture','director_preview','director_asset','public_thumbnail'));
drop table if exists qc_record;
