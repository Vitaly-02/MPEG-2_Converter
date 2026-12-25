namespace eval ::ui {
    variable shell #dce5f6
    variable paper #f5f8ff
    variable lineColor #98abc9
    variable ink #142745
    variable muted #435777
    variable mode near
    variable codecMode copy
    variable transferStatus {Копирование дорожек без перекодирования}
    variable chip {STREAM COPY}
    variable recursive 0
    variable outputDir {}
    variable busy 0
    variable numSources 0
    variable sourceCount {0 источников}
    variable current {Ожидание запуска}
    variable activity {}
    variable statusText {Готов к работе}
}

wm title . {Camera Transfer · MPEG-2 → MP4}
wm geometry . 940x748
wm minsize . 820 666
. configure -background $::ui::shell
grid columnconfigure . 0 -weight 1
grid rowconfigure . 1 -weight 1

set family [font actual TkDefaultFont -family]
set mono [font actual TkFixedFont -family]
font create Body -family $family -size 10
font create Strong -family $family -size 10 -weight bold
font create Small -family $family -size 9
font create Title -family $family -size 33 -weight bold
font create Sub -family $family -size 11
font create Mono -family $mono -size 9
font create MonoBold -family $mono -size 9 -weight bold

ttk::style theme use clam
ttk::style configure TButton -font Body -padding {9 5} \
    -background #ecf1fa -foreground #193251 -bordercolor #879dba -lightcolor #ffffff -darkcolor #a8b8d2
ttk::style map TButton -background {disabled #edf0f6 pressed #c0d0e7 active #ffffff} \
    -foreground {disabled #69788e}
ttk::style configure Transfer.TButton -font Strong -padding {16 6} \
    -background #20408a -foreground #ffffff -bordercolor #172d61 -lightcolor #567fc1 -darkcolor #192e68
ttk::style map Transfer.TButton -background {disabled #dee5f3 pressed #172d61 active #3058ac} \
    -foreground {disabled #536583}
ttk::style configure TCheckbutton -font Body -background $::ui::paper -foreground $::ui::ink -padding {0 2}
ttk::style configure TRadiobutton -font Body -background $::ui::paper -foreground $::ui::ink -padding {0 2}
ttk::style map TCheckbutton -background [list active $::ui::paper] -foreground {disabled #687789}
ttk::style map TRadiobutton -background [list active $::ui::paper] -foreground {disabled #687789}
ttk::style configure TEntry -padding 4 -font Body -bordercolor #a1afc5
ttk::style map TEntry -fieldbackground {disabled #e6ecf7 !disabled #ffffff}
ttk::style configure Horizontal.TProgressbar -background #6ec1fa \
    -troughcolor #c9d6ec -bordercolor #8a9fbe -lightcolor #d9f6ff -darkcolor #3d82c5 -thickness 12

# Draw the masthead as native canvas vectors. The narrow highlights, orbital
# rings and format badges are inspired by early-2000s media utilities.
canvas .hero -height 122 -highlightthickness 0 -background #10274d
grid .hero -row 0 -column 0 -sticky ew
proc ::ui::paintHero {w h} {
    .hero delete all
    for {set y 0} {$y < $h} {incr y 2} {
        set t [expr {double($y)/max(1,$h-1)}]
        set color [format {#%02x%02x%02x} [expr {int(38-21*$t)}] [expr {int(76-40*$t)}] [expr {int(140-65*$t)}]]
        .hero create rectangle 0 $y $w [expr {$y+2}] -outline {} -fill $color
    }
    .hero create line 0 1 $w 1 -fill #83bbe8
    .hero create line 0 [expr {$h-2}] $w [expr {$h-2}] -fill #82d9f7
    set cx [expr {$w-88}]
    set cy 58
    foreach {radius color width} {55 #638dbe 1 43 #afe8fd 2 37 #518ec5 2 26 #284e84 1 18 #68c7ee 1} {
        .hero create oval [expr {$cx-$radius}] [expr {$cy-$radius}] [expr {$cx+$radius}] [expr {$cy+$radius}] \
            -outline $color -width $width
    }
    .hero create arc [expr {$cx-55}] 3 [expr {$cx+55}] 113 \
        -start 40 -extent 75 -style arc -outline #d1f6fc -width 2
    .hero create polygon [expr {$cx-4}] 47 [expr {$cx-4}] 69 [expr {$cx+12}] 58 \
        -fill #baf2ff -outline #e7fcff
    set chip [expr {$w-278}]
    .hero create line [expr {$chip-35}] 58 [expr {$cx-57}] 58 -fill #4679ae
    .hero create rectangle $chip 45 [expr {$chip+116}] 71 -fill #193a65 -outline #78a7d2
    .hero create text [expr {$chip+58}] 58 -tags badge -text $::ui::chip -fill #c4f4ff -font MonoBold
    .hero create text 24 22 -anchor w -text {CAMERA TRANSFER   /   VIDEO ARCHIVE} -fill #c4e8fb -font MonoBold
    .hero create text 22 60 -anchor w -text {MPEG-2 → MP4} -fill #ffffff -font Title
    .hero create text 25 101 -anchor w -text {Видео с камеры для просмотра и архива} -fill #d8edff -font Sub
}
bind .hero <Configure> {::ui::paintHero %w %h}

frame .work -background $::ui::shell
grid .work -row 1 -column 0 -sticky nsew -padx 16 -pady 13
grid columnconfigure .work 0 -weight 3 -minsize 400
grid columnconfigure .work 1 -weight 2 -minsize 322
grid rowconfigure .work 0 -weight 1
grid rowconfigure .work 1 -weight 1

proc ::ui::panel {path label} {
    variable paper
    variable lineColor
    frame $path -background $paper -borderwidth 1 -relief solid \
        -highlightthickness 1 -highlightbackground $lineColor
    ::label $path.heading -text $label -background #e4ecfa -foreground #234870 \
        -font MonoBold -anchor w -padx 11 -pady 6
    grid columnconfigure $path 0 -weight 1
    grid $path.heading -row 0 -column 0 -sticky ew
}
proc ::ui::label {path args} {
    variable paper
    variable ink
    ::label $path -background $paper -foreground $ink -font Body -anchor w {*}$args
}
proc ::ui::emit {event} { event generate . <<$event>> }

::ui::panel .work.queue {01   /   ИСТОЧНИКИ}
grid .work.queue -row 0 -column 0 -sticky nsew -padx {0 10}
grid rowconfigure .work.queue 2 -weight 1
frame .work.queue.tools -background $::ui::paper
ttk::button .work.queue.tools.files -text {+ Файлы} -command {::ui::emit ChooseFiles}
ttk::button .work.queue.tools.dir -text {+ Папка} -command {::ui::emit ChooseFolder}
ttk::button .work.queue.tools.remove -text {Удалить} -command {::ui::emit RemovePaths}
ttk::button .work.queue.tools.clear -text {Очистить} -command {::ui::emit ClearPaths}
pack .work.queue.tools.files .work.queue.tools.dir .work.queue.tools.remove .work.queue.tools.clear -side left -padx {0 5}
grid .work.queue.tools -row 1 -column 0 -sticky w -padx 10 -pady {8 6}
frame .work.queue.items -background $::ui::paper
listbox .work.queue.items.list -height 5 -width 28 -font Mono -background #ffffff \
    -foreground #203650 -selectbackground #23549b -selectforeground #ffffff -selectmode extended \
    -exportselection 0 -highlightthickness 1 -highlightbackground #a1b0c9 -highlightcolor #467ac1 \
    -borderwidth 0 -yscrollcommand {.work.queue.items.v set} -xscrollcommand {.work.queue.items.h set}
ttk::scrollbar .work.queue.items.v -orient vertical -command {.work.queue.items.list yview}
ttk::scrollbar .work.queue.items.h -orient horizontal -command {.work.queue.items.list xview}
label .work.queue.items.empty -text {Добавьте видеофайлы или папку} \
    -background #ffffff -foreground #526681 -font Body -padx 10 -pady 3
grid .work.queue.items.list -row 0 -column 0 -sticky nsew
grid .work.queue.items.v -row 0 -column 1 -sticky ns
grid .work.queue.items.h -row 1 -column 0 -sticky ew
grid rowconfigure .work.queue.items 0 -weight 1
grid columnconfigure .work.queue.items 0 -weight 1
grid .work.queue.items -row 2 -column 0 -sticky nsew -padx 10
frame .work.queue.options -background $::ui::paper
ttk::checkbutton .work.queue.options.recursive -text {Включая подкаталоги} -variable ::ui::recursive
::ui::label .work.queue.options.count -textvariable ::ui::sourceCount -font Small -foreground $::ui::muted -anchor e
pack .work.queue.options.recursive -side left
pack .work.queue.options.count -side right
grid .work.queue.options -row 3 -column 0 -sticky ew -padx 10 -pady {5 6}
bind .work.queue.items.list <<ListboxSelect>> {::ui::sync}
bind .work.queue.items.list <Delete> {::ui::emit RemovePaths; break}

::ui::panel .work.output {02   /   СОХРАНЕНИЕ}
grid .work.output -row 0 -column 1 -sticky nsew
ttk::radiobutton .work.output.near -text {Рядом с исходниками} \
    -variable ::ui::mode -value near -command {::ui::sync}
ttk::radiobutton .work.output.custom -text {В выбранную папку} \
    -variable ::ui::mode -value folder -command {::ui::sync; focus .work.output.folder.entry}
grid .work.output.near -row 1 -column 0 -sticky w -padx 11 -pady {8 0}
grid .work.output.custom -row 2 -column 0 -sticky w -padx 11
frame .work.output.folder -background $::ui::paper
ttk::entry .work.output.folder.entry -textvariable ::ui::outputDir -width 11
ttk::button .work.output.folder.browse -text {Обзор…} -command {::ui::emit ChooseOutput}
pack .work.output.folder.browse -side right -padx {6 0}
pack .work.output.folder.entry -side left -fill x -expand 1
grid .work.output.folder -row 3 -column 0 -sticky ew -padx 11 -pady {4 5}
frame .work.output.modes -background $::ui::paper
grid .work.output.modes -row 4 -column 0 -sticky ew -padx 11 -pady {3 6}
::ui::label .work.output.modes.caption -text {Режим обработки} -font Strong
pack .work.output.modes.caption -side top -anchor w
foreach {id title} {
    copy {Копировать дорожки (MPEG-2)}
    compatible {Для монтажа и просмотра (H.264 + AAC)}
    lossless {Без потерь (H.264 с проверкой кадров)}
} {
    ttk::radiobutton .work.output.modes.$id -text $title -variable ::ui::codecMode -value $id -command {::ui::selectCodec}
    pack .work.output.modes.$id -side top -anchor w
}
proc ::ui::selectCodec {} {
    variable codecMode
    variable chip
    variable transferStatus
    switch $codecMode {
        copy {
            set chip {STREAM COPY}
            set transferStatus {Копирование дорожек без перекодирования}
        }
        compatible {
            set chip {H.264 / AAC}
            set transferStatus {H.264 High + AAC · сжатие с потерями}
        }
        lossless {
            set chip {LOSSLESS}
            set transferStatus {H.264 без потерь · исходный звук}
        }
    }
    .hero itemconfigure badge -text $chip
    status $transferStatus normal
}

::ui::panel .work.run {03   /   КОНВЕРТАЦИЯ}
grid .work.run -row 1 -column 0 -columnspan 2 -sticky nsew -pady {10 0}
grid rowconfigure .work.run 3 -weight 1
frame .work.run.controls -background $::ui::paper
ttk::button .work.run.controls.start -text {▶  Конвертировать} -style Transfer.TButton -command {::ui::emit StartTransfer}
ttk::button .work.run.controls.stop -text {Остановить} -command {::ui::emit StopTransfer}
::ui::label .work.run.controls.current -textvariable ::ui::current -font Strong -width 24
::ui::label .work.run.controls.activity -textvariable ::ui::activity -font Small -foreground $::ui::muted -anchor e
pack .work.run.controls.stop .work.run.controls.start -side right -padx {8 0}
pack .work.run.controls.activity -side right -padx 5
pack .work.run.controls.current -side left -fill x -expand 1
grid .work.run.controls -row 1 -column 0 -sticky ew -padx 10 -pady {7 5}
ttk::progressbar .work.run.bar -mode determinate -maximum 1
grid .work.run.bar -row 2 -column 0 -sticky ew -padx 10 -pady {0 7}
frame .work.run.logs -background #101f37
text .work.run.logs.text -height 5 -width 30 -wrap word -relief flat -borderwidth 0 \
    -highlightthickness 0 -background #101f37 -foreground #e0edfe \
    -selectbackground #315891 -selectforeground #ffffff -font Mono -padx 9 -pady 6 \
    -state disabled -yscrollcommand {.work.run.logs.v set}
ttk::scrollbar .work.run.logs.v -orient vertical -command {.work.run.logs.text yview}
pack .work.run.logs.v -side right -fill y
pack .work.run.logs.text -side left -fill both -expand 1
grid .work.run.logs -row 3 -column 0 -sticky nsew -padx 10 -pady {0 8}
.work.run.logs.text tag configure dim -foreground #b5c7e2
.work.run.logs.text tag configure warn -foreground #ffd294
.work.run.logs.text tag configure ok -foreground #a9f1dc

frame .foot -background #bdcce6 -borderwidth 1 -relief raised
label .foot.status -textvariable ::ui::statusText -anchor w -background #bdcce6 \
    -foreground #1c3b66 -font Body -padx 9 -pady 4
label .foot.mode -text {LOCAL  /  FFmpeg} -anchor e -background #bdcce6 \
    -foreground #1c3b66 -font MonoBold -padx 9 -pady 4
pack .foot.mode -side right
pack .foot.status -side left -fill x -expand 1
grid .foot -row 2 -column 0 -sticky ew

proc ::ui::selection {} { .work.queue.items.list curselection }
proc ::ui::sources {args} {
    variable numSources [llength $args]
    variable sourceCount "Источники: $numSources"
    .work.queue.items.list delete 0 end
    if {$numSources > 0} {
        .work.queue.items.list insert end {*}$args
        place forget .work.queue.items.empty
    } else {
        place .work.queue.items.empty -in .work.queue.items.list -x 9 -y 7
    }
    sync
}
proc ::ui::sync {} {
    variable busy
    variable mode
    variable numSources
    set idleState [expr {$busy ? {disabled} : {!disabled}}]
    foreach w {.work.queue.tools.files .work.queue.tools.dir .work.queue.options.recursive
            .work.output.near .work.output.custom .work.output.folder.browse
            .work.output.modes.copy .work.output.modes.compatible .work.output.modes.lossless} {
        $w state $idleState
    }
    .work.queue.items.list configure -state [expr {$busy ? {disabled} : {normal}}]
    .work.queue.tools.remove state [expr {!$busy && [selection] ne {} ? {!disabled} : {disabled}}]
    foreach w {.work.queue.tools.clear .work.run.controls.start} {
        $w state [expr {!$busy && $numSources > 0 ? {!disabled} : {disabled}}]
    }
    .work.output.folder.entry state [expr {!$busy && $mode eq {folder} ? {!disabled} : {disabled}}]
    .work.run.controls.stop state [expr {$busy ? {!disabled} : {disabled}}]
}
proc ::ui::line {text {tag normal}} {
    set w .work.run.logs.text
    set tail [expr {[lindex [$w yview] 1] > .999}]
    $w configure -state normal
    $w insert end "$text\n" $tag
    set lastLine [lindex [split [$w index end] .] 0]
    if {$lastLine > 200} { $w delete 1.0 [expr {$lastLine-200}].0 }
    if {$tail} { $w see end }
    $w configure -state disabled
}
proc ::ui::status {text tone} {
    set ::ui::statusText "●  $text"
    set colors [dict create ok #123e43 warn #623a17 normal #1c3b66]
    .foot.status configure -foreground [dict get $colors $tone]
}
proc ::ui::begin {} {
    set ::ui::busy 1
    set ::ui::current {Поиск файлов…}
    set ::ui::activity {}
    set w .work.run.logs.text
    $w configure -state normal
    $w delete 1.0 end
    $w configure -state disabled
    line $::ui::transferStatus normal
    line {Поиск источников MPEG-2…} dim
    .work.run.bar configure -mode indeterminate -maximum 100 -value 0
    .work.run.bar start 25
    status {Подготовка очереди} normal
    sync
}
proc ::ui::meter {count total} {
    .work.run.bar stop
    .work.run.bar configure -mode determinate -maximum [expr {max(1,$total)}] -value $count
}
proc ::ui::setup {text percent} {
    set ::ui::current $text
    status $text normal
    if {$percent >= 0} {
        meter $percent 100
        set ::ui::activity "$percent%"
    } else {
        set ::ui::activity {}
        if {[.work.run.bar cget -mode] ne {indeterminate}} {
            .work.run.bar configure -mode indeterminate -maximum 100 -value 0
            .work.run.bar start 25
        }
    }
}
proc ::ui::transfer {count total name} {
    meter $count $total
    set ::ui::current "[expr {$count+1}] / $total   $name"
    set ::ui::activity {}
    status $::ui::transferStatus normal
}
proc ::ui::stopping {} {
    .work.run.controls.stop state disabled
    set ::ui::current {Остановка…}
    set ::ui::activity {}
    status {Остановка текущей операции} warn
}
proc ::ui::finish {summary tone} {
    set ::ui::busy 0
    if {[.work.run.bar cget -mode] eq {indeterminate}} { meter 0 1 }
    set ::ui::current {Ожидание запуска}
    set ::ui::activity {}
    line $summary $tone
    status $summary $tone
    sync
}

bind . <Control-o> {::ui::emit ChooseFiles; break}
bind . <Control-Shift-O> {::ui::emit ChooseFolder; break}
bind . <Control-Return> {::ui::emit StartTransfer; break}
bind . <Escape> {::ui::emit StopTransfer; break}
::ui::sync
::ui::line {Добавьте источники и нажмите «Конвертировать».} dim
::ui::status {Готов к работе} normal
