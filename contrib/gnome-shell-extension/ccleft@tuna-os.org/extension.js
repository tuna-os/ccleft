// ccleft quota indicator. Reads the /readings JSON served by `ccleft serve`
// (same data contract as the tuna-desktop panel indicator) and shows the
// tightest binding window in the top bar, with one popup row per reading.
import GLib from 'gi://GLib';
import GObject from 'gi://GObject';
import Soup from 'gi://Soup';
import St from 'gi://St';
import {Extension} from 'resource:///org/gnome/shell/extensions/extension.js';
import * as Main from 'resource:///org/gnome/shell/ui/main.js';
import * as PanelMenu from 'resource:///org/gnome/shell/ui/panelMenu.js';
import * as PopupMenu from 'resource:///org/gnome/shell/ui/popupMenu.js';

// A reading's state decides the severity; ok readings use remaining_pct.
export function summarize(reading) {
    const state = reading.state ?? 'error';
    const wins = (reading.windows ?? []).filter(w => w.binding && w.remaining_pct != null);
    const tight = wins.reduce((a, w) => (a === null || w.remaining_pct < a.remaining_pct ? w : a), null);
    const name = reading.account ? `${reading.provider} ${reading.account.slice(0, 6)}` : reading.provider;
    let text;
    if (tight)
        text = `${Math.round(tight.remaining_pct)}% left (${tight.id})`;
    else
        text = reading.cause ? `${state}: ${reading.cause}` : state;
    if (reading.stale)
        text += ' [stale]';
    return {name, state, text, pct: tight ? tight.remaining_pct : null};
}

export function panelLabel(readings) {
    const measured = readings.map(summarize).filter(s => s.pct !== null);
    if (measured.length === 0)
        return readings.length ? '–' : '?';
    return `${Math.round(Math.min(...measured.map(s => s.pct)))}%`;
}

const Indicator = GObject.registerClass(
class CcleftIndicator extends PanelMenu.Button {
    _init(settings) {
        super._init(0.0, 'ccleft quota');
        this._settings = settings;
        this._session = new Soup.Session({timeout: 15});
        this._label = new St.Label({text: '?', y_align: 2 /* Clutter.ActorAlign.CENTER */});
        this.add_child(this._label);
        this._rows = new PopupMenu.PopupMenuSection();
        this.menu.addMenuItem(this._rows);
        this.menu.addMenuItem(new PopupMenu.PopupSeparatorMenuItem());
        const refresh = new PopupMenu.PopupMenuItem('Refresh now');
        refresh.connect('activate', () => this._refresh());
        this.menu.addMenuItem(refresh);
        this._schedule();
        this._refresh();
    }

    _schedule() {
        const secs = this._settings.get_int('refresh-seconds');
        this._timer = GLib.timeout_add_seconds(GLib.PRIORITY_DEFAULT, secs, () => {
            this._refresh();
            return GLib.SOURCE_CONTINUE;
        });
    }

    _show(rows, label) {
        this._label.set_text(label);
        this._rows.removeAll();
        for (const r of rows)
            this._rows.addMenuItem(new PopupMenu.PopupMenuItem(r, {reactive: false}));
    }

    _refresh() {
        let msg;
        try {
            msg = Soup.Message.new('GET', this._settings.get_string('url'));
        } catch (e) {
            this._show([`bad URL: ${e.message}`], '!');
            return;
        }
        this._session.send_and_read_async(msg, GLib.PRIORITY_DEFAULT, null, (session, res) => {
            try {
                const bytes = session.send_and_read_finish(res);
                if (msg.get_status() !== Soup.Status.OK)
                    throw new Error(`HTTP ${msg.get_status()}`);
                const out = JSON.parse(new TextDecoder().decode(bytes.get_data()));
                const readings = out.readings ?? [];
                const rows = readings.map(summarize).map(s => `${s.name}: ${s.text}`);
                this._show(rows.length ? rows : ['no readings'], panelLabel(readings));
            } catch (e) {
                this._show([`ccleft unreachable: ${e.message}`], '!');
            }
        });
    }

    destroy() {
        if (this._timer) {
            GLib.source_remove(this._timer);
            this._timer = null;
        }
        this._session?.abort();
        super.destroy();
    }
});

export default class CcleftExtension extends Extension {
    enable() {
        this._indicator = new Indicator(this.getSettings());
        Main.panel.addToStatusArea(this.uuid, this._indicator);
    }

    disable() {
        this._indicator?.destroy();
        this._indicator = null;
    }
}
