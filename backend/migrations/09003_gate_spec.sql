-- 太行二开：审批卡补规格（设计见 docs/太行tabtv二开_系统设计_2026-11-29.md §14.5）
--
-- 审批卡原来只有「模型 + 总价 + 提示词」，看不出这笔钱买的是几秒、几条、什么画幅，也看不出总价怎么算的。
-- spec 在受理时由服务端算好存下（时长、条数、计价单位与数量、单价、画幅、清晰度、是否带音频），
-- 之后不重算：批准的是当时看到的那一版，事后改了单价，这张卡上的数字也不变。
-- 旧记录没有规格，默认 {}（界面据此不显示规格行，不会编一个出来）。
-- +goose Up

alter table gate_record add column spec jsonb not null default '{}'::jsonb;

-- +goose Down

alter table gate_record drop column spec;
