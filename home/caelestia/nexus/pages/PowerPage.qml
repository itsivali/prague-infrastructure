pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import Quickshell
import Quickshell.Io
import Quickshell.Services.UPower
import Caelestia.Config
import Caelestia.I18n
import qs.components
import qs.components.controls
import qs.services
import qs.modules.nexus.common

// Power & battery: charge and battery health, the power profile, when the
// screen locks, turns off and sleeps (Caelestia's idle timeouts), and what
// the lid does (logind, set in Nix).
PageBase {
    id: root

    title: Tr.tr("Power & battery")

    readonly property var bat: UPower.displayDevice
    readonly property string batDir: "/sys/class/power_supply/BAT0"
    property real energyFull: 0
    property real energyDesign: 0
    property int cycles: -1
    property string lidAction
    property string lidDocked

    readonly property real health: energyDesign > 0 ? energyFull / energyDesign : -1

    readonly property list<MenuItem> profileItems: [
        MenuItem {
            text: Tr.tr("Power saver")
            icon: "energy_savings_leaf"
            value: PowerProfile.PowerSaver
        },
        MenuItem {
            text: Tr.tr("Balanced")
            icon: "balance"
            value: PowerProfile.Balanced
        },
        MenuItem {
            text: Tr.tr("Performance")
            icon: "rocket_launch"
            value: PowerProfile.Performance
        }
    ]
    readonly property var availableProfiles: profileItems.filter(i => i.value !== PowerProfile.Performance || PowerProfiles.hasPerformanceProfile)

    function duration(s: real): string {
        if (!s || s <= 0)
            return "";
        const h = Math.floor(s / 3600);
        const m = Math.round((s % 3600) / 60);
        return h > 0 ? Tr.tr("%1 h %2 min").arg(h).arg(m) : Tr.tr("%1 min").arg(m);
    }

    function stateText(): string {
        if (!bat?.isLaptopBattery)
            return Tr.tr("No battery");
        switch (bat.state) {
        case UPowerDeviceState.Charging:
            return Tr.tr("Charging, full in %1").arg(duration(bat.timeToFull) || "…");
        case UPowerDeviceState.FullyCharged:
            return Tr.tr("Fully charged");
        case UPowerDeviceState.PendingCharge:
            return Tr.tr("Plugged in, not charging");
        default:
            return UPower.onBattery ? Tr.tr("On battery, %1 left").arg(duration(bat.timeToEmpty) || "…") : Tr.tr("Plugged in");
        }
    }

    // The idle timeout whose action is one of names, or null
    function idleEntry(names: list<string>): var {
        const all = GlobalConfig.general.idle.timeouts.values ?? [];
        for (let i = 0; i < all.length; i++) {
            const a = all[i].idleAction;
            const key = typeof a === "string" ? a : (a ?? []).join(" ");
            if (names.some(n => key.indexOf(n) !== -1))
                return {
                    index: i,
                    entry: all[i]
                };
        }
        return null;
    }

    function setIdle(names: list<string>, minutes: real): void {
        const e = idleEntry(names);
        if (e)
            GlobalConfig.general.idle.timeouts.at(e.index).timeout = Math.round(minutes * 60);
    }

    function lidText(v: string): string {
        return ({
                suspend: Tr.tr("Sleep"),
                hibernate: Tr.tr("Hibernate"),
                lock: Tr.tr("Lock"),
                poweroff: Tr.tr("Shut down"),
                ignore: Tr.tr("Do nothing")
            })[v] ?? v;
    }

    ColumnLayout {
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.top: parent.top
        width: root.cappedWidth
        spacing: Tokens.spacing.extraSmall / 2

        // PageBase only accepts a single Item child, so helpers live in the layout
        FileView {
            path: `${root.batDir}/energy_full`
            printErrors: false
            onLoaded: root.energyFull = parseFloat(text()) || 0
        }

        FileView {
            path: `${root.batDir}/energy_full_design`
            printErrors: false
            onLoaded: root.energyDesign = parseFloat(text()) || 0
        }

        FileView {
            path: `${root.batDir}/cycle_count`
            printErrors: false
            onLoaded: root.cycles = parseInt(text())
        }

        Process {
            running: true
            command: ["busctl", "get-property", "org.freedesktop.login1", "/org/freedesktop/login1", "org.freedesktop.login1.Manager", "HandleLidSwitch", "HandleLidSwitchDocked"]
            stdout: StdioCollector {
                onStreamFinished: {
                    const vals = text.trim().split("\n").map(l => l.replace(/^s "|"$/g, ""));
                    root.lidAction = vals[0] ?? "";
                    root.lidDocked = vals[1] ?? "";
                }
            }
        }

        SectionHeader {
            first: true
            text: Tr.tr("Battery")
        }

        InfoRow {
            first: true
            icon: UPower.onBattery ? "battery_5_bar" : "battery_charging_full"
            label: root.bat?.isLaptopBattery ? `${Math.round((root.bat.percentage ?? 0) * 100)}%` : Tr.tr("Battery")
            value: root.bat?.changeRate ? Tr.tr("%1 W").arg(Math.abs(root.bat.changeRate).toFixed(1)) : ""
            subtext: root.stateText()
        }

        InfoRow {
            last: true
            icon: root.health >= 0 && root.health < 0.6 ? "battery_alert" : "health_metrics"
            iconColour: root.health >= 0 && root.health < 0.6 ? Colours.palette.m3error : Colours.palette.m3onSurfaceVariant
            label: Tr.tr("Battery health")
            value: root.health >= 0 ? `${Math.round(root.health * 100)}%` : "—"
            subtext: root.health >= 0 ? Tr.tr("Holds %1 of %2 Wh when new%3").arg((root.energyFull / 1e6).toFixed(1)).arg((root.energyDesign / 1e6).toFixed(1)).arg(root.cycles > 0 ? Tr.tr(", %1 cycles").arg(root.cycles) : "") + (root.health < 0.6 ? Tr.tr(" · consider a replacement") : "") : ""
        }

        SectionHeader {
            text: Tr.tr("Power mode")
        }

        SelectRow {
            first: true
            last: !PowerProfiles.degradationReason
            label: Tr.tr("Power profile")
            subtext: Tr.tr("Balanced suits most work; Power saver stretches the battery")
            menuItems: root.availableProfiles
            active: root.availableProfiles.find(i => i.value === PowerProfiles.profile) ?? root.availableProfiles[0]
            onSelected: item => PowerProfiles.profile = item.value
        }

        StepperRow {
            last: true
            label: Tr.tr("Low battery warning")
            subtext: Tr.tr("Percent at which the critical battery warning appears")
            value: GlobalConfig.general.battery.criticalLevel
            from: 3
            to: 30
            stepSize: 1
            onMoved: v => GlobalConfig.general.battery.criticalLevel = Math.round(v)
        }

        SectionHeader {
            text: Tr.tr("Screen & sleep")
        }

        StepperRow {
            first: true
            visible: !!root.idleEntry(["lock"])
            label: Tr.tr("Lock after (minutes)")
            subtext: Tr.tr("Idle time before the screen locks")
            value: (root.idleEntry(["lock"])?.entry.timeout ?? 0) / 60
            from: 1
            to: 120
            stepSize: 1
            onMoved: v => root.setIdle(["lock"], v)
        }

        StepperRow {
            visible: !!root.idleEntry(["dpms"])
            label: Tr.tr("Screen off after (minutes)")
            subtext: Tr.tr("Idle time before the display turns off")
            value: (root.idleEntry(["dpms"])?.entry.timeout ?? 0) / 60
            from: 1
            to: 180
            stepSize: 1
            onMoved: v => root.setIdle(["dpms"], v)
        }

        StepperRow {
            visible: !!root.idleEntry(["suspend", "sleep"])
            label: Tr.tr("Sleep after (minutes)")
            subtext: Tr.tr("Idle time before the laptop sleeps")
            value: (root.idleEntry(["suspend", "sleep"])?.entry.timeout ?? 0) / 60
            from: 5
            to: 480
            stepSize: 5
            onMoved: v => root.setIdle(["suspend", "sleep"], v)
        }

        ToggleRow {
            text: Tr.tr("Lock before sleeping")
            checked: GlobalConfig.general.idle.lockBeforeSleep
            onToggled: GlobalConfig.general.idle.lockBeforeSleep = checked
        }

        ToggleRow {
            text: Tr.tr("Stay awake while media plays")
            checked: GlobalConfig.general.idle.inhibitWhenAudio
            onToggled: GlobalConfig.general.idle.inhibitWhenAudio = checked
        }

        ToggleRow {
            last: true
            text: Tr.tr("Stay awake while charging")
            checked: GlobalConfig.general.idle.inhibitWhenCharging
            onToggled: GlobalConfig.general.idle.inhibitWhenCharging = checked
        }

        SectionHeader {
            text: Tr.tr("Lid")
        }

        InfoRow {
            first: true
            last: true
            icon: "laptop_chromebook"
            label: Tr.tr("When the lid closes")
            value: root.lidAction ? root.lidText(root.lidAction) : "…"
            subtext: Tr.tr("Docked: %1 · set in Nix (services.logind)").arg(root.lidDocked ? root.lidText(root.lidDocked) : "…")
        }
    }
}
