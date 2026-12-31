pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import Quickshell
import Quickshell.Io
import Caelestia.Config
import Caelestia.I18n
import qs.components
import qs.components.controls
import qs.services
import qs.modules.nexus.common

// Keyboard & touchpad: Hyprland's input options, applied live with
// `hyprctl eval` and kept in hypr-user.lua between the caelestia:input
// markers (loaded after the Nix config, like Display's block).
PageBase {
    id: root

    title: Tr.tr("Keyboard & touchpad")

    readonly property string luaPath: `${Paths.config}/hypr-user.lua`
    readonly property string blockBegin: "-- >>> caelestia:input (managed by the shell, do not edit) >>>"
    readonly property string blockEnd: "-- <<< caelestia:input <<<"

    // Option name -> [hyprctl option, kind]; kind is how it reads back
    readonly property var options: ({
            kb_layout: ["input:kb_layout", "str"],
            kb_options: ["input:kb_options", "str"],
            repeat_rate: ["input:repeat_rate", "int"],
            repeat_delay: ["input:repeat_delay", "int"],
            sensitivity: ["input:sensitivity", "float"],
            natural_scroll: ["input:touchpad:natural_scroll", "bool"],
            tap_to_click: ["input:touchpad:tap_to_click", "bool"],
            disable_while_typing: ["input:touchpad:disable_while_typing", "bool"],
            scroll_factor: ["input:touchpad:scroll_factor", "float"]
        })
    readonly property list<string> touchpadKeys: ["natural_scroll", "tap_to_click", "disable_while_typing", "scroll_factor"]

    property var cfg: ({})
    property bool loaded

    readonly property bool capsIsCtrl: (cfg.kb_options ?? "").split(",").includes("ctrl:nocaps")

    function load(): void {
        const names = Object.keys(root.options);
        readProc.command = ["sh", "-c", names.map(k => `hyprctl -j getoption ${root.options[k][0]} | tr -d '\\n'; echo`).join("; ")];
        readProc.running = false;
        readProc.running = true;
    }

    function lua(v: var): string {
        return typeof v === "string" ? `"${v.replace(/["\\]/g, "")}"` : `${v}`;
    }

    // The input table as Lua: top-level options, then touchpad = { … }
    function table(): string {
        const top = [], pad = [];
        for (const k of Object.keys(root.cfg)) {
            (root.touchpadKeys.includes(k) ? pad : top).push(`${k} = ${lua(root.cfg[k])}`);
        }
        return `{ ${top.join(", ")}${pad.length ? `, touchpad = { ${pad.join(", ")} }` : ""} }`;
    }

    function set(key: string, value: var): void {
        const c = Object.assign({}, root.cfg);
        c[key] = value;
        root.cfg = c;
        Quickshell.execDetached(["hyprctl", "eval", `hl.config({ input = ${root.table()} })`]);
        saveTimer.restart();
    }

    function stripBlock(src: string): string {
        const i = src.indexOf(root.blockBegin);
        if (i === -1)
            return src;
        const j = src.indexOf(root.blockEnd, i);
        if (j === -1)
            return src;
        return src.slice(0, i) + src.slice(j + root.blockEnd.length);
    }

    function save(): void {
        let src = "";
        try {
            src = String(luaFile.text() ?? "");
        } catch (e) {
            src = "";
        }
        const block = ["", root.blockBegin, `hl.config({ input = ${root.table()} })`, root.blockEnd].join("\n");
        luaFile.setText(`${stripBlock(src).replace(/\s+$/, "")}\n${block}\n`);
    }

    Component.onCompleted: load()

    ColumnLayout {
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.top: parent.top
        width: root.cappedWidth
        spacing: Tokens.spacing.extraSmall / 2

        // PageBase only accepts a single Item child, so helpers live in the layout
        Process {
            id: readProc

            stdout: StdioCollector {
                onStreamFinished: {
                    const c = {};
                    for (const line of text.trim().split("\n")) {
                        try {
                            const o = JSON.parse(line);
                            const key = Object.keys(root.options).find(k => root.options[k][0] === o.option);
                            if (!key)
                                continue;
                            const kind = root.options[key][1];
                            c[key] = kind === "bool" ? !!(o.bool ?? o.int) : (o[kind] ?? "");
                        } catch (e) {}
                    }
                    root.cfg = c;
                    root.loaded = true;
                }
            }
        }

        FileView {
            id: luaFile

            path: root.luaPath
            printErrors: false
        }

        // Sliders move in many small steps: save once they settle
        Timer {
            id: saveTimer

            interval: 800
            onTriggered: root.save()
        }

        SectionHeader {
            first: true
            text: Tr.tr("Keyboard")
        }

        TextFieldRow {
            first: true
            label: Tr.tr("Layouts")
            subtext: Tr.tr("XKB layouts, comma-separated, e.g. us,de")
            value: root.cfg.kb_layout ?? ""
            smallField: true
            onEditingFinished: v => {
                if (v.trim() && v.trim() !== root.cfg.kb_layout)
                    root.set("kb_layout", v.trim().replace(/\s+/g, ""));
            }
        }

        ToggleRow {
            text: Tr.tr("Caps Lock is Ctrl")
            subtext: Tr.tr("ctrl:nocaps")
            checked: root.capsIsCtrl
            enabled: root.loaded
            onToggled: {
                const opts = (root.cfg.kb_options ?? "").split(",").filter(o => o && o !== "ctrl:nocaps");
                if (checked)
                    opts.push("ctrl:nocaps");
                root.set("kb_options", opts.join(","));
            }
        }

        StepperRow {
            label: Tr.tr("Repeat rate")
            subtext: Tr.tr("Characters per second while a key is held")
            value: root.cfg.repeat_rate ?? 25
            from: 10
            to: 80
            stepSize: 5
            onMoved: v => root.set("repeat_rate", Math.round(v))
        }

        StepperRow {
            last: true
            // TRANSLATORS: ms is the millisecond unit, leave it untranslated
            label: Tr.tr("Repeat delay (ms)")
            subtext: Tr.tr("How long a key is held before it repeats")
            value: root.cfg.repeat_delay ?? 600
            from: 150
            to: 1000
            stepSize: 50
            onMoved: v => root.set("repeat_delay", Math.round(v))
        }

        SectionHeader {
            text: Tr.tr("Touchpad")
        }

        ToggleRow {
            first: true
            text: Tr.tr("Tap to click")
            checked: !!root.cfg.tap_to_click
            enabled: root.loaded
            onToggled: root.set("tap_to_click", checked)
        }

        ToggleRow {
            text: Tr.tr("Natural scrolling")
            subtext: Tr.tr("Content moves with your fingers")
            checked: !!root.cfg.natural_scroll
            enabled: root.loaded
            onToggled: root.set("natural_scroll", checked)
        }

        ToggleRow {
            text: Tr.tr("Disable while typing")
            checked: !!root.cfg.disable_while_typing
            enabled: root.loaded
            onToggled: root.set("disable_while_typing", checked)
        }

        SliderRow {
            icon: "swipe_vertical"
            label: Tr.tr("Scroll speed")
            // scroll_factor 0.2–2.0 on the 0–1 slider
            value: ((root.cfg.scroll_factor ?? 1) - 0.2) / 1.8
            valueLabel: `${(root.cfg.scroll_factor ?? 1).toFixed(1)}×`
            onMoved: v => root.set("scroll_factor", Math.round((0.2 + v * 1.8) * 10) / 10)
        }

        SliderRow {
            last: true
            icon: "speed"
            label: Tr.tr("Pointer speed")
            // sensitivity −1–1 on the 0–1 slider
            value: ((root.cfg.sensitivity ?? 0) + 1) / 2
            valueLabel: `${(root.cfg.sensitivity ?? 0) > 0 ? "+" : ""}${(root.cfg.sensitivity ?? 0).toFixed(1)}`
            onMoved: v => root.set("sensitivity", Math.round((v * 2 - 1) * 10) / 10)
        }

        InfoRow {
            Layout.topMargin: Tokens.spacing.large
            first: true
            last: true
            icon: "info"
            label: Tr.tr("Kept in hypr-user.lua")
            subtext: Tr.tr("Overrides the Nix defaults; delete the caelestia:input block to go back to them")
        }
    }
}
