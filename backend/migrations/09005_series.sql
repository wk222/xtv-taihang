-- 太行二开：系列（连续剧）。系列 = 文件夹；一集 = 文件夹里的一个项目（一块画布）。
-- 角色卡的「固定外观描述」每集逐字复用，保跨集长相不漂；智能体按项目所在文件夹自动读取。
-- +goose Up

alter table folder add column is_series boolean not null default false;
alter table folder add column logline   text    not null default '';
-- 全剧圣经：集数表、场景表、画面与声音规则（用户与智能体都可改，不进每轮提示词）。
alter table folder add column bible     text    not null default '';
-- 精简记忆：每一轮都会进智能体系统提示词，控制篇幅（应用层限 1500 字）。
alter table folder add column memory    text    not null default '';

-- 集号；null = 不属于任何一集（系列主页、番外等）。同一文件夹内同一集号不要求唯一：
-- 允许一集做多个版本，列表按集号再按创建时间排。
alter table project add column episode_no integer;
alter table project add constraint ck_project_episode_no check (episode_no is null or episode_no between 1 and 9999);
create index idx_project_episode on project (folder_id, episode_no) where folder_id is not null and status = 'active';

create table series_character (
    id            bigint       primary key,
    workspace_id  bigint       not null,
    folder_id     bigint       not null references folder(id) on delete cascade,
    name          varchar(64)  not null,
    -- 固定外观描述：物种/品种、毛色或服装、体型、最显眼的 1~2 个特征。逐字复用，不改写。
    appearance    text         not null default '',
    voice         text         not null default '',
    note          text         not null default '',
    -- 参考图的媒体 ID（字符串数组，防 JS 精度丢失）。
    ref_media_ids jsonb        not null default '[]'::jsonb,
    sort          integer      not null default 0,
    created_at    timestamptz  not null default now(),
    updated_at    timestamptz  not null default now(),
    constraint uk_series_character_name unique (folder_id, name)
);
create index idx_series_character_folder on series_character (folder_id, sort);

-- +goose Down
drop table if exists series_character;
drop index if exists idx_project_episode;
alter table project drop constraint if exists ck_project_episode_no;
alter table project drop column if exists episode_no;
alter table folder drop column if exists memory;
alter table folder drop column if exists bible;
alter table folder drop column if exists logline;
alter table folder drop column if exists is_series;
