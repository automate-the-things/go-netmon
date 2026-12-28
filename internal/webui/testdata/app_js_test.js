// Tests for static/js/app.js, run under node by TestAppJS (appjs_test.go).
//
// app.js is a browser script: one class and a DOMContentLoaded hook. It is
// loaded into a vm context with just enough of a DOM, and the class is used
// through its prototype so the constructor (which builds the page) never runs.
'use strict';

const assert = require('assert');
const fs = require('fs');
const vm = require('vm');

const source = fs.readFileSync(process.argv[2], 'utf8');

const tests = [];
const test = (name, fn) => tests.push({ name, fn });

// A tile element as updatePanelTile touches it.
function tileElement() {
    return {
        dataset: { waiting: '1' },
        textContent: '',
        innerHTML: '',
        querySelectorAll: () => [],
    };
}

// An app instance built without its constructor, from a document whose
// getElementById answers with the given element. globals replace those of the
// browser it is given by default.
function loadWithElement(element, globals = {}) {
    return loadWithLookup(() => element, globals);
}

// The same, from a document that looks elements up with getElementById.
function loadWithLookup(getElementById, globals = {}) {
    const context = {
        console: { log() {}, warn() {}, error() {} },
        document: { addEventListener() {}, getElementById },
        window: {},
        WebSocket: { OPEN: 1 },
        setTimeout, clearTimeout,
        ...globals,
    };
    vm.createContext(context);
    vm.runInContext(source, context, { filename: 'app.js' });
    const App = vm.runInContext('MonitoringApp', context);
    const app = Object.create(App.prototype);
    app.clearStatusNoData = () => {};
    app.markClippedReadings = () => {};
    app.escapeHtml = s => String(s);
    app.escapeAttr = s => String(s);
    return app;
}

function rowNames(html) {
    return [...html.matchAll(/<span class="panel-row-name">([^<]*)<\/span>/g)].map(m => m[1]);
}

test('multi-reading info metric on an indexed panel keeps the row identity in its names', () => {
    const element = tileElement();
    const app = loadWithElement(element);
    const panel = {
        type: 'text',
        title: 'Entity info',
        metric: 'snmp_entity_info',
        index_labels: ['ent_index'],
        series_labels: ['ent_name'],
    };
    const metrics = [
        { metric: { ent_index: '1', ent_name: 'Fan1', model: 'F-100', serial: 'A1' }, value: 1 },
        { metric: { ent_index: '2', ent_name: 'Fan2', model: 'F-100', serial: 'B2' }, value: 1 },
    ];
    app.updatePanelTile({ panel, elementId: 'x' }, metrics);

    const names = rowNames(element.innerHTML);
    assert.deepStrictEqual(names, [
        'Fan1 ent_name', 'Fan1 model', 'Fan1 serial',
        'Fan2 ent_name', 'Fan2 model', 'Fan2 serial',
    ]);
});

test('multi-reading info metric on an unindexed panel keeps the bare label', () => {
    const element = tileElement();
    const app = loadWithElement(element);
    const panel = { type: 'text', title: 'System', metric: 'snmp_system_info', index_labels: [] };
    app.updatePanelTile({ panel, elementId: 'x' }, [
        { metric: { sys_name: 'sw1', sys_descr: 'Switch' }, value: 1 },
    ]);
    assert.deepStrictEqual(rowNames(element.innerHTML), ['sys_descr', 'sys_name']);
});

// A render that throws part way through subscribeToPanels must not
// leave a subscription recorded that was never sent.
function subscribeApp(sent) {
    const app = loadWithElement(null);
    app.activeSubscriptions = new Map();
    app.ws = { readyState: 1, send: m => sent.push(JSON.parse(m)) };
    app.WS_OPEN = 1;
    app.panelElementId = (d, m, p) => `${d}-${m}-${p.query}`;
    app.backfillPanel = () => Promise.resolve();
    return app;
}

test('a panel that throws while subscribing leaves no subscription recorded', () => {
    const sent = [];
    const app = subscribeApp(sent);
    app.initializeEmptyChart = (id) => {
        if (id.endsWith('bad')) throw new Error('chart will not initialise');
    };
    const panels = [
        { type: 'gauge', query: 'good', metric: 'm1' },
        { type: 'gauge', query: 'bad', metric: 'm2' },
    ];
    assert.throws(() => app.subscribeToPanels('dev', 'MIB', panels), /initialise/);
    assert.strictEqual(app.activeSubscriptions.has('dev-MIB'), false);
    assert.strictEqual(sent.length, 0);
});

test('a successful subscribeToPanels records and sends the subscription', () => {
    const sent = [];
    const app = subscribeApp(sent);
    app.initializeEmptyChart = () => {};
    app.subscribeToPanels('dev', 'MIB', [{ type: 'gauge', query: 'q1', metric: 'm1' }]);
    assert.strictEqual(app.activeSubscriptions.has('dev-MIB'), true);
    assert.deepStrictEqual(sent.map(m => m.queries), [['q1']]);
});

// renderBell draws an /api/alarms answer and returns what the bell shows.
function renderBell(state) {
    const element = () => {
        const classes = new Set();
        return {
            textContent: '', innerHTML: '', hidden: false, classes,
            classList: { toggle: (name, on) => (on ? classes.add(name) : classes.delete(name)) },
            setAttribute() {},
        };
    };
    const elements = {
        alarmBadge: element(), alarmBellBtn: element(),
        alarmList: element(), alarmWatching: element(),
    };
    loadWithLookup(id => elements[id]).renderAlarms(state);
    return {
        list: elements.alarmList.innerHTML,
        watching: elements.alarmWatching.textContent,
        degraded: elements.alarmBellBtn.classes.has('is-degraded'),
    };
}

test('an empty bell says how many rules could not be evaluated when only some failed', () => {
    const bell = renderBell({ alarms: [], count: 0, configured: 6, unevaluated: 2 });
    assert.match(bell.list, /2 of 6 rules could not be evaluated/);
    assert.match(bell.list, /not an all-clear/);
    assert.doesNotMatch(bell.list, /None of the rules/);
    assert.strictEqual(bell.watching, '2 of 6 rules could not be evaluated');
    assert.strictEqual(bell.degraded, true);
});

test('an empty bell says none of the rules could be evaluated when all failed', () => {
    const bell = renderBell({ alarms: [], count: 0, configured: 6, unevaluated: 6 });
    assert.match(bell.list, /None of the rules could be evaluated/);
    assert.match(bell.list, /not an all-clear/);
    assert.strictEqual(bell.watching, '6 of 6 rules could not be evaluated');
    assert.strictEqual(bell.degraded, true);
});

test('a bell with alarms firing still says which rules could not be evaluated', () => {
    const alarm = { rule: 'link-down', severity: 'critical', summary: 'Link down' };
    const bell = renderBell({ alarms: [alarm], count: 1, configured: 6, unevaluated: 1 });
    assert.match(bell.list, /Link down/);
    assert.strictEqual(bell.watching, '1 of 6 rules could not be evaluated');
    assert.strictEqual(bell.degraded, true);
});

test('a bell whose rules were all evaluated reads as an all-clear', () => {
    // The API leaves the field out when it is zero.
    const bell = renderBell({ alarms: [], count: 0, configured: 6 });
    assert.match(bell.list, /Nothing is firing/);
    assert.strictEqual(bell.watching, '6 rules watching');
    assert.strictEqual(bell.degraded, false);
});

// The device form as the app touches it: fields by name, and the elements it
// finds by id. A select takes only a value it has an option for, as in a browser.
function deviceForm() {
    const select = (...values) => {
        let current = values[0];
        const options = values.map(value => ({ value }));
        return {
            options,
            appendChild(option) { options.push(option); },
            get value() { return current; },
            set value(v) { current = options.some(o => o.value === v) ? v : ''; },
        };
    };
    const fields = { community: { value: 'public' } };
    for (const name of ['id', 'name', 'address', 'port', 'enabled', 'username', 'auth_password', 'priv_password']) {
        fields[name] = { value: '' };
    }
    fields.snmp_version = select('v2c', 'v1', 'v3');
    fields.auth_protocol = select('SHA', 'MD5', '');
    fields.priv_protocol = select('AES', 'DES', '');
    return {
        fields,
        reset() { fields.community.value = 'public'; },
        querySelector: selector => fields[/name="([^"]+)"/.exec(selector)[1]],
    };
}

// An app on that form whose server answers every request with one response.
function deviceApp(response) {
    const form = deviceForm();
    const elements = { deviceForm: form };
    const requests = [];
    const notices = [];
    const app = loadWithElement(null, {
        document: {
            addEventListener() {},
            createElement: () => ({}),
            getElementById: id => (elements[id] ||= { textContent: '', innerHTML: '', hidden: false }),
            querySelector: form.querySelector,
        },
        fetch: async (url, options) => {
            requests.push(options);
            return response;
        },
    });
    app.showModal = () => {};
    app.closeModal = () => {};
    app.loadStoredDevices = async () => {};
    app.showNotification = message => notices.push(message);
    return { app, form, elements, requests, notices };
}

const formData = values => ({ get: name => values[name] ?? null });

test('the device page states whether a credential is set, not its value', () => {
    const { app, elements } = deviceApp();
    app.renderDeviceInfo({ name: 'a', address: 'b', snmp_version: 'v2c', community_set: true });
    assert.match(elements.deviceInfo.innerHTML, /Community:<\/label>\s*<span>Set</);
    app.renderDeviceInfo({ name: 'a', address: 'b', snmp_version: 'v2c', community_set: false });
    assert.match(elements.deviceInfo.innerHTML, /Community:<\/label>\s*<span>Not set</);

    app.renderDeviceInfo({ name: 'a', address: 'b', snmp_version: 'v3', auth_password_set: true });
    assert.match(elements.deviceInfo.innerHTML, /Authentication password:<\/label>\s*<span>Set</);
    assert.match(elements.deviceInfo.innerHTML, /Privacy password:<\/label>\s*<span>Not set</);
    assert.doesNotMatch(elements.deviceInfo.innerHTML, /Community/);
});

test('the edit form opens with an empty community that may stay empty', async () => {
    const device = { id: 4, name: 'a', address: 'b', snmp_version: 'v2c', port: 161, community_set: true };
    const { app, form } = deviceApp({ ok: true, json: async () => device });
    await app.showEditDeviceModal(4);
    assert.strictEqual(form.fields.community.value, '');
    assert.strictEqual(form.fields.community.required, false);

    // A new device must be given one.
    app.showAddDeviceModal();
    assert.strictEqual(form.fields.community.value, 'public');
    assert.strictEqual(form.fields.community.required, true);
});

// The server drops a passphrase whose protocol is gone, so the form must not
// change a protocol by being opened and saved.
test('the edit form keeps the protocols of a v3 device', async () => {
    const device = { id: 4, name: 'a', address: 'b', snmp_version: 'v3', auth_protocol: 'SHA256' };
    const { app, form } = deviceApp({ ok: true, json: async () => device });
    await app.showEditDeviceModal(4);
    assert.strictEqual(form.fields.auth_protocol.value, 'SHA256');
    assert.strictEqual(form.fields.priv_protocol.value, '');
});

test('saving a device sends only the community that was typed', async () => {
    const { app, requests } = deviceApp({ ok: true });
    const values = { id: '4', name: 'a', address: 'b', snmp_version: 'v2c', port: '161', community: '' };
    await app.saveDevice(formData(values));
    await app.saveDevice(formData({ ...values, community: 'typed' }));
    const [blank, typed] = requests.map(r => JSON.parse(r.body));
    assert.strictEqual('community' in blank, false);
    assert.strictEqual(typed.community, 'typed');
});

test('a refused save shows the reason the server gave', async () => {
    const { app, notices } = deviceApp({ ok: false, status: 400, text: async () => 'credentials missing\n' });
    await app.saveDevice(formData({ id: '4', name: 'a', address: 'b', snmp_version: 'v2c', port: '161' }));
    assert.deepStrictEqual(notices, ['Failed to update device: credentials missing']);
});

test('the import plan names a redacted change by its mark, without a value', () => {
    const app = loadWithElement(null);
    const report = {
        counts: { devices_updated: 1 },
        devices: [{
            action: 'update', name: 'core-01', fields: [
                { field: 'address', from: 'a', to: 'b' },
                { field: 'some_secret', from: '', to: '', redacted: true },
            ],
        }],
    };
    assert.strictEqual(app.describeImportPlan(report), '1 device changed. some_secret: changed on 1 device.');

    // A create carries no fields, and a plan without redacted changes is its counts.
    report.devices = [{ action: 'create', name: 'edge-01', detail: 'c' }];
    assert.strictEqual(app.describeImportPlan(report), '1 device changed.');
});

// neededFor asks what max_oids the object picker raises the cap to for one
// object. A row is [oid, kind, reason, table_oid], in the server's order.
function neededFor(rows, oid) {
    const app = loadWithElement(null);
    const objects = rows.map(([id, kind, reason, table]) =>
        ({ oid: id, kind, reason, table_oid: table, polled: reason === 'polled' }));
    app.objectPicker = { plan: { objects }, index: new Map(objects.map(o => [o.oid, o])) };
    return app.maxOidsNeededFor(app.objectPicker.index.get(oid));
}

test('raising the cap past a dropped table counts the table once', () => {
    const capped = 'capped-by-max-oids';
    const plan = [
        ['1.1', 'scalar', 'polled'],
        ['1.2', 'table', capped],
        ['1.2.1', 'entry', capped],
        ['1.2.1.1', 'column', 'not-accessible', '1.2'],
        ['1.2.1.2', 'column', capped, '1.2'],
        ['1.2.1.3', 'column', capped, '1.2'],
        ['1.3', 'scalar', capped],
    ];
    assert.strictEqual(neededFor(plan, '1.2'), 2);
    // The walk of the table returns the column, so the table is enough.
    assert.strictEqual(neededFor(plan, '1.2.1.3'), 2);
    assert.strictEqual(neededFor(plan, '1.3'), 3);
});

test('raising the cap counts a column that is polled on its own', () => {
    const capped = 'capped-by-max-oids';
    const plan = [
        ['1.2', 'table', 'excluded-by-filter'],
        ['1.2.1', 'entry', 'covered-by-table-walk'],
        ['1.2.1.1', 'column', 'polled', '1.2'],
        ['1.2.1.2', 'column', capped, '1.2'],
        ['1.4.1.1', 'column', capped, '1.4'],
        ['1.5', 'scalar', capped],
    ];
    assert.strictEqual(neededFor(plan, '1.2.1.2'), 2);
    assert.strictEqual(neededFor(plan, '1.5'), 4);
});

// cappedTablePicker is the object picker on a plan whose cap of 1 is spent by a
// scalar, which drops the table after it, its row node and its column.
function cappedTablePicker() {
    const app = loadWithElement(null);
    const capped = 'capped-by-max-oids';
    const objects = [
        { oid: '1.1', name: 'sysThing', kind: 'scalar', reason: 'polled', polled: true },
        { oid: '1.2', name: 'fooTable', kind: 'table', reason: capped, polled: false },
        { oid: '1.2.1', name: 'fooEntry', kind: 'entry', reason: capped, polled: false },
        { oid: '1.2.1.1', name: 'fooValue', kind: 'column', reason: capped, table_oid: '1.2', polled: false },
    ];
    app.objectPicker = {
        plan: { objects },
        index: new Map(objects.map(o => [o.oid, o])),
        intents: new Map(),
        expanded: null,
        draft: {
            enabled: true, max_oids: 1,
            include_names: [], exclude_names: [], include_oids: [], exclude_oids: [],
        },
    };
    app.descriptionTriggerHtml = () => '';
    app.repaintObjectPickerList = () => {};
    app.buildObjectGroups();
    return app;
}

test('a capped row node is read-only and names its table as the control', () => {
    const app = cappedTablePicker();
    const { index } = app.objectPicker;
    const table = index.get('1.2');
    const row = app.renderObjectPickerRow(index.get('1.2.1'), table);

    assert.ok(!row.includes('type="checkbox"'), row);
    assert.ok(!row.includes('data-object-oid'), row);
    assert.ok(row.includes('capped-by-max-oids'), row);
    assert.ok(row.includes('Tick fooTable to raise the cap'), row);

    // The table and its column stay operable, and only they and the scalar count as configurable.
    assert.ok(app.renderObjectPickerRow(table).includes('data-object-oid="1.2"'));
    assert.ok(app.renderObjectPickerRow(index.get('1.2.1.1'), table).includes('data-object-oid="1.2.1.1"'));
    assert.strictEqual(app.objectPickerTotals().configurable, 3);
});

test('ticking a capped table selects it, raises the cap and updates its row node', () => {
    const app = cappedTablePicker();
    const { index, draft, intents } = app.objectPicker;
    const table = index.get('1.2');
    app.toggleObjectSelection('1.2', true);

    assert.strictEqual(draft.max_oids, 2);
    assert.strictEqual(app.objectChecked(table), true);
    assert.deepStrictEqual([...intents.keys()], ['1.2']);

    const row = app.renderObjectPickerRow(index.get('1.2.1'), table);
    assert.ok(!row.includes('type="checkbox"'), row);
    assert.ok(row.includes('fooTable is ticked, so its walk returns this row once saved'), row);
});

(async () => {
    let failed = 0;
    for (const { name, fn } of tests) {
        try {
            await fn();
            console.log(`ok   ${name}`);
        } catch (error) {
            failed++;
            console.log(`FAIL ${name}\n${error.stack}`);
        }
    }
    process.exit(failed ? 1 : 0);
})();
