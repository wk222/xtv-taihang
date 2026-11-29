# 生成机检黄金样本的输入：手写边界用例 + 固定种子的随机拼接用例（480 条上下）。
# 只在改规则 / 改样本时运行；产物 testdata/lint_cases.json 入库，Go 测试直接读。随后运行 gen_lint_golden.py 出标准答案。
# 注意：PowerShell 把弯引号当成字符串定界符，所以弯引号一律用变量拼，不写字面量。
$ErrorActionPreference = 'Stop'
$out = Join-Path $PSScriptRoot '..\..\..\backend\internal\council\domain\testdata\lint_cases.json'
New-Item -ItemType Directory -Force (Split-Path $out) | Out-Null

$L2 = [string][char]0x201C; $R2 = [string][char]0x201D; $L1 = [string][char]0x2018; $R1 = [string][char]0x2019
$DQ = [string][char]0x22

function Rep([string]$s, [int]$n) { $s * $n }
$cases = [System.Collections.Generic.List[object]]::new()
function Add-Case([string]$name, [string]$text) { $script:cases.Add([ordered]@{ name = $name; text = $text }) }

Add-Case 'empty' ''
Add-Case 'blank' "  `n`t  "
Add-Case 'fullwidth_space_only' "`u{3000} `u{00a0}"
Add-Case 'c0_separator_only' "`u{1c}`u{1d}"
Add-Case 'ok_both_ends' '无字幕。四条狗站在老卫生室门口，镜头缓慢推近。最后画面干净无字幕。'
Add-Case 'no_subtitle_at_all' '四条狗站在门口，镜头推近。'
Add-Case 'subtitle_head_only' ('不要字幕。' + (Rep '狗' 300))
Add-Case 'subtitle_tail_only' ((Rep '狗' 300) + '无字幕')
Add-Case 'head_inside_217' ((Rep '狗' 217) + '无字幕')
Add-Case 'head_just_out_218' ((Rep '狗' 218) + '无字幕')
Add-Case 'head_just_out_219' ((Rep '狗' 219) + '无字幕')
Add-Case 'tail_len_160' ('无字幕' + (Rep '狗' 157))
Add-Case 'tail_len_161' ('无字幕' + (Rep '狗' 158))
Add-Case 'tail_len_100' ('无字幕' + (Rep '狗' 97))
Add-Case 'subtitle_alt2' ('字幕一律不出现。' + (Rep '狗' 50) + '字幕禁止')
Add-Case 'subtitle_alt2_far' ('字幕' + (Rep '啊' 13) + '禁止')
Add-Case 'subtitle_alt2_near' ('字幕' + (Rep '啊' 12) + '禁止')
Add-Case 'neg_gap_24' ('不要' + (Rep '啊' 24) + '字幕')
Add-Case 'neg_gap_25' ('不要' + (Rep '啊' 25) + '字幕')
Add-Case 'neg_newline_blocks' "不要`n字幕"
Add-Case 'neg_period_blocks' '不要。字幕'
Add-Case 'neg_clean' '画面干净，字幕区域留空，干净字幕'
Add-Case 'quote_corner' '无字幕。他说「你好吗」然后离开。无字幕'
Add-Case 'quote_double_corner' '无字幕。他说『你好吗』然后离开。无字幕'
Add-Case 'quote_curly' "无字幕。他说${L2}你好吗${R2}然后离开。无字幕"
Add-Case 'quote_straight' "无字幕。他说${DQ}你好吗朋友${DQ}然后离开。无字幕"
Add-Case 'quote_single_curly' "无字幕。他说${L1}你好吗${R1}然后离开。无字幕"
Add-Case 'quote_english_only' "无字幕。${L2}720p${R2}和「abc」。无字幕"
Add-Case 'quote_one_han' '无字幕。「好」。无字幕'
Add-Case 'quote_one_han_one_ascii' '无字幕。「好a」。无字幕'
Add-Case 'quote_two_han' '无字幕。「你好」。无字幕'
Add-Case 'quote_61' ('无字幕。「' + (Rep '你' 61) + '」。无字幕')
Add-Case 'quote_60' ('无字幕。「' + (Rep '你' 60) + '」。无字幕')
Add-Case 'quote_newline_inside' "无字幕。「你好`n吗」。无字幕"
Add-Case 'quote_nested_corner' '无字幕。「你好「再见」吗」。无字幕'
Add-Case 'quote_curly_inside_corner' "无字幕。「你好${L2}再见${R2}吗」。无字幕"
Add-Case 'quote_many' '无字幕。「一二」「三四」「五六」「七八」「九十」。无字幕'
Add-Case 'quote_mixed_order' "无字幕。${L2}甲乙丙${R2}「丁戊己」${DQ}庚辛壬${DQ}『癸子丑』${L1}寅卯辰${R1}。无字幕"
Add-Case 'quote_truncate_12' ('无字幕。「' + (Rep '你' 20) + '」。无字幕')
Add-Case 'quote_emoji' '无字幕。「你好😀吗」。无字幕'
Add-Case 'quote_adjacent' '无字幕。「你好」「再见」。无字幕'
Add-Case 'quote_straight_newline' "无字幕。${DQ}你好吗`n再见吗${DQ}。无字幕"
Add-Case 'quote_unclosed' '无字幕。「你好吗。无字幕'
Add-Case 'hang_plain' '无字幕。狗探头看着镜头。无字幕'
Add-Case 'hang_negated' '无字幕。不要探头。无字幕'
Add-Case 'hang_prev_clause' '无字幕。不要乱动，探头。无字幕'
Add-Case 'hang_list' '无字幕。不要探头、悬空、漂浮。无字幕'
Add-Case 'hang_window_60' ('无字幕。不要' + (Rep '啊' 58) + '探头。无字幕')
Add-Case 'hang_window_61' ('无字幕。不要' + (Rep '啊' 59) + '探头。无字幕')
Add-Case 'hang_window_edge_clean' ('不要' + (Rep '啊' 58) + '探头')
Add-Case 'hang_window_edge_dirty' ('不要' + (Rep '啊' 59) + '探头')
Add-Case 'hang_multi' '无字幕。探头，扒着栏杆，悬空。无字幕'
Add-Case 'hang_double' '无字幕。不要探头。狗探头。无字幕'
Add-Case 'hang_substring' '无字幕。趴在栏杆上。无字幕'
Add-Case 'hang_meiyou' '无字幕。没有探头。无字幕'
Add-Case 'hang_wu' '无字幕。无悬浮。无字幕'
Add-Case 'hang_bie' '无字幕。别搭在围栏上。无字幕'
Add-Case 'hang_semicolon_ascii' '无字幕。不要探头;探头。无字幕'
Add-Case 'hang_semicolon_cn' '无字幕。不要探头；探头。无字幕'
Add-Case 'hang_newline' "无字幕。不要探头`n探头。无字幕"
Add-Case 'hang_bu_alone' '无字幕。不探头。无字幕'
Add-Case 'hang_all_words' '无字幕。探头扒着扒在趴在栏趴在围栏搭在栏搭在围栏挂在栏挂在围栏前爪搭扒栏悬空悬浮漂浮。无字幕'
Add-Case 'hang_emoji_before' ('无字幕。' + (Rep '😀' 70) + '探头。无字幕')
Add-Case 'audio_no_mouth' '无字幕。参考音频1说话。无字幕'
Add-Case 'audio_with_mouth' '无字幕。参考音频1，嘴巴持续开合。无字幕'
Add-Case 'audio_fullwidth_digit' '无字幕。音频１里的台词。无字幕'
Add-Case 'audio_arabic_digit' '无字幕。音频٣里的台词。无字幕'
Add-Case 'audio_space_digit' '无字幕。音频 2 里的台词。无字幕'
Add-Case 'audio_fullwidth_space_digit' "无字幕。音频`u{3000}3里的台词。无字幕"
Add-Case 'audio_nbsp_digit' "无字幕。音频`u{00a0}3里的台词。无字幕"
Add-Case 'audio_nel_digit' "无字幕。音频`u{0085}3里的台词。无字幕"
Add-Case 'audio_fs_digit' "无字幕。音频`u{1c}3里的台词。无字幕"
Add-Case 'audio_bgm_no_digit' '无字幕。背景音频很轻。无字幕'
Add-Case 'narration' '无字幕。旁白音色温柔。无字幕'
Add-Case 'mouth_only' '无字幕。张嘴。无字幕'
Add-Case 'all_rules' "狗探头，说${L2}你好吗${R2}，参考音频1。"
Add-Case 'english_only' 'A dog stands at the door. No subtitles.'
Add-Case 'crlf' "无字幕。`r`n四条狗`r`n无字幕"
Add-Case 'emoji_head_boundary' ((Rep '😀' 219) + '无字幕')
Add-Case 'emoji_head_inside' ((Rep '😀' 217) + '无字幕')
Add-Case 'realistic_good' ('无字幕、无文字、无水印，画面干净。竖屏 9:16，30 秒，写实电影质感。' +
    '图1=老陆（黑背老狗），图2=卫生室门口。镜头一：低机位，四脚着地的老陆站在卫生室台阶下，缓慢推近。' +
    '镜头二：中景，老陆抬头看向门牌，镜头固定。镜头三：特写，牌匾上的字清晰可见，来自图2。' +
    '旁白音色低沉，说话者嘴巴持续明显开合对口型。结尾定格在牌匾特写，与开头呼应。无字幕。')
Add-Case 'realistic_bad' ("四条狗在卫生室门口，老陆说：${L2}今天谁来看病？${R2}图1=老陆。镜头一：老陆探头看向屋里，参考音频1。" +
    '镜头二：老陆扒着栏杆。镜头三：牌匾特写。')

# 固定种子的随机拼接：规则片段 + 噪声，覆盖组合与边界。
$frags = @('无字幕', '不要字幕', '字幕一律不出现', '干净', '「你好吗」', "${L2}再见吧${R2}", '『走吧走吧』', "${DQ}回家了${DQ}", "${L1}等等${R1}",
    '探头', '扒着', '悬空', '漂浮', '搭在围栏', '前爪搭', '不要', '没有', '别', '无', '不', '，', '。', '；', ';', '、', "`n",
    '参考音频1', '音频２', '旁白音', '张嘴', '口型', '嘴巴', '狗', '镜头推近', '老陆', '卫生室', '字幕', '禁止', '😀', 'A', '1', ' ')
$rng = [System.Random]::new(20261129)
for ($i = 0; $i -lt 400; $i++) {
    $n = $rng.Next(3, 70)
    $sb = [System.Text.StringBuilder]::new()
    for ($j = 0; $j -lt $n; $j++) {
        if ($rng.Next(0, 12) -eq 0) { [void]$sb.Append('啊' * $rng.Next(1, 90)) }
        else { [void]$sb.Append($frags[$rng.Next(0, $frags.Count)]) }
    }
    Add-Case ('fuzz_{0:D3}' -f $i) $sb.ToString()
}

$json = $cases | ConvertTo-Json -Depth 4 -Compress
[System.IO.File]::WriteAllText($out, $json, [System.Text.UTF8Encoding]::new($false))
"cases: $($cases.Count) -> $out"
