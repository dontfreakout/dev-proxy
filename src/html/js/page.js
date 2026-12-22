// The vhost page: reads /vhosts.json, draws the groups and handles the input.
// The rules (groups, icons, search, keys) are in hosts.js. A classic script.
'use strict';

(() => {
    const VHOSTS_URL = '/vhosts.json';
    const REFRESH_INTERVAL = 5000; // 5 seconds
    const COLLAPSE_THRESHOLD = 16; // The list starts closed with more hosts
    const THEME_KEY = 'devproxy-theme'; // 'light' or 'dark'; no value: the system theme
    const VIEW_KEY = 'devproxy-view'; // 'cards' or 'list'
    const GROUPS_KEY = 'devproxy-groups'; // [["<view>:<group>", open], ...], set by the user
    const GROUPS_MAX = 100; // Old projects drop out of GROUPS_KEY

    // Badge texts of the icon classes of getServiceIconClass()
    const BADGES = {
        'icon-api': 'API', 'icon-fe': 'FE', 'icon-cdn': 'CDN', 'icon-docs': 'DOC', 'icon-admin': 'IS',
        'icon-mailpit': 'MAIL', 'icon-npm': 'NPM', 'icon-rabbitmq': 'RMQ',
        'icon-kafka': 'KFK', 'icon-db': 'DB', 'icon-default': 'SVC',
    };
    const CHEVRON_PATH = 'M7 4l6 6-6 6';
    const COPY_PATH = 'M7 7V3h10v10h-4M3 7h10v10H3z';

    const root = document.documentElement;
    const byId = id => document.getElementById(id);
    const search = byId('search');
    const groupsElement = byId('groups');
    const help = byId('help');

    // The page also works without localStorage: then it remembers nothing.
    const storage = {
        get(key) { try { return localStorage.getItem(key); } catch { return null; } },
        set(key, value) {
            try {
                if (value === null) localStorage.removeItem(key); else localStorage.setItem(key, value);
            } catch { /* not saved */ }
        },
    };

    let hosts = null; // The last good list, null before the first one
    let updatedAt = null; // The time of that list
    let state = 'loading'; // 'loading', 'live', 'starting' (no list yet) or 'failed'
    let autoRefresh = true;
    let lastDrawn = ''; // To draw only when something changed
    let view = root.dataset.view;
    let query = '';
    let current = null; // The host name of the marked row
    const openGroups = readOpenGroups();

    // ---- Groups that the user opened or closed

    function readOpenGroups() {
        try { return new Map(JSON.parse(storage.get(GROUPS_KEY))); } catch { return new Map(); }
    }

    function isOpen(group) {
        if (query) return true;
        return openGroups.get(`${view}:${group}`) ?? (view === 'cards' || hosts.length <= COLLAPSE_THRESHOLD);
    }

    function setOpen(groups, open) {
        groups.forEach(group => {
            openGroups.delete(`${view}:${group}`); // To the end: the newest entries stay
            openGroups.set(`${view}:${group}`, open);
        });
        storage.set(GROUPS_KEY, JSON.stringify([...openGroups].slice(-GROUPS_MAX)));
        draw();
    }

    // ---- Drawing. Names come from containers: always text, never HTML.

    function element(tag, className, ...children) {
        const node = document.createElement(tag);
        if (className) node.className = className;
        node.append(...children);
        return node;
    }

    function icon(path) {
        const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
        svg.setAttribute('class', 'icon');
        svg.setAttribute('viewBox', '0 0 20 20');
        svg.setAttribute('aria-hidden', 'true');
        svg.append(document.createElementNS('http://www.w3.org/2000/svg', 'path'));
        svg.firstChild.setAttribute('d', path);
        return svg;
    }

    const marked = text => markParts(text, query).map(part => part.hit ? element('mark', '', part.text) : part.text);

    function drawRow(host) {
        const iconClass = getServiceIconClass(host);
        const [start, rest] = splitHostName(host);

        const badge = element('span', `badge ${iconClass}`, BADGES[iconClass]);
        badge.setAttribute('aria-hidden', 'true');
        const link = element('a', 'link', badge,
            element('span', 'service', ...marked(serviceName(host))),
            element('span', 'host', element('b', '', ...marked(start)), ...marked(rest)));
        link.id = `host-${host.name}`;
        link.href = host.url;
        link.title = host.url;
        link.dataset.host = host.name;

        const copy = element('button', 'copy', icon(COPY_PATH), element('span', '', 'Copy'));
        copy.type = 'button';
        copy.title = 'Copy URL';
        copy.setAttribute('aria-label', `Copy the URL of ${host.name}`);
        copy.addEventListener('click', () => copyUrl(copy, host.url));

        return element('li', 'row', link, copy);
    }

    function drawGroup(name, members, hue, index) {
        const open = isOpen(name);
        const heading = element('button', 'heading', icon(CHEVRON_PATH),
            element('span', 'count', String(members.length)), element('span', 'name', ...marked(name)));
        heading.type = 'button';
        heading.setAttribute('aria-expanded', open);
        heading.setAttribute('aria-controls', `group-${index}`);
        heading.setAttribute('aria-label', `${name}, ${countText(members.length)}`);
        heading.addEventListener('click', () => { if (!query) setOpen([name], !open); });

        const rows = element('ul', 'rows', ...members
            .sort((a, b) => serviceName(a).localeCompare(serviceName(b), 'en') || a.name.localeCompare(b.name, 'en'))
            .map(drawRow));
        rows.id = `group-${index}`;
        rows.hidden = !open;

        const section = element('section', 'group', element('h2', '', heading), rows);
        section.dataset.group = name;
        section.style.setProperty('--hue', hue);
        return section;
    }

    const countText = count => count === 1 ? '1 host' : `${count} hosts`;

    function draw() {
        const all = hosts || [];
        const shown = all.filter(host => matchesSearch(host, query));
        const groups = groupHosts(shown);
        const names = Object.keys(groups).sort();
        // From all hosts: a search does not change the colours.
        const hues = groupHues(Object.keys(groupHosts(all)));

        // The new elements replace the old ones: keep the place of the keyboard.
        const active = document.activeElement;
        const activeRow = active.closest('.row');
        const activeHost = activeRow && linkOf(activeRow).dataset.host;
        const activePart = active.classList.contains('copy') ? '.copy' : '.link';
        const activeGroup = active.classList.contains('heading') ? groupOf(active) : null;

        groupsElement.style.setProperty('--groups', names.length || 1);
        groupsElement.replaceChildren(...names.map((name, i) => drawGroup(name, groups[name], hues[name], i)));

        if (activeHost) byId(`host-${activeHost}`)?.closest('.row').querySelector(activePart).focus({ preventScroll: true });
        if (activeGroup) headingOf(activeGroup)?.focus({ preventScroll: true });
        const visible = visibleLinks().map(link => link.dataset.host);
        mark(visible.includes(current) ? current : (query && visible[0]) || null);

        drawState(all.length, shown.length);
    }

    function drawState(total, found) {
        byId('search-count').textContent = query ? `${found} of ${total}` : '/';
        byId('loading').hidden = state !== 'loading';
        byId('no-hosts').hidden = !hosts || total > 0;
        byId('no-match').hidden = !total || found > 0;
        byId('no-match-query').textContent = query;
        byId('keys').hidden = !found;

        const toggleAll = byId('toggle-all');
        toggleAll.hidden = !total || query !== '';
        toggleAll.textContent = groupsElement.querySelector('.heading[aria-expanded=false]') ? 'Open all' : 'Close all';

        const notice = byId('notice');
        notice.hidden = state !== 'failed' && state !== 'starting';
        notice.dataset.kind = state === 'starting' ? 'wait' : 'error';
        if (state === 'starting') {
            notice.replaceChildren(element('strong', '', 'The proxy is starting.'), ' The list appears in a few seconds.');
        } else if (state === 'failed') {
            notice.replaceChildren(element('strong', '', 'The proxy does not answer.'),
                updatedAt ? ` This list is from ${updatedAt.toLocaleTimeString()}.` : '',
                ' Start the proxy again, for example with ', element('code', '', './start-proxy.sh'), '.');
        }

        const refreshButton = byId('refresh');
        const failed = state === 'failed';
        refreshButton.dataset.state = !autoRefresh ? 'paused' : failed ? 'failed' : 'live';
        refreshButton.setAttribute('aria-pressed', autoRefresh);
        byId('refresh-text').textContent = !autoRefresh ? 'Paused' : failed ? 'No answer' : 'Live';
    }

    // ---- Data

    async function refresh() {
        let response = null;
        try {
            response = await fetch(VHOSTS_URL, { cache: 'no-store' });
        } catch { /* no answer */ }

        if (!response || !response.ok) {
            state = 'failed';
        } else {
            try {
                const data = await response.json();
                if (!Array.isArray(data)) throw new TypeError('not a list');
                hosts = data;
                updatedAt = new Date();
                state = 'live';
            } catch {
                // Right after the start there is no vhosts.json: the proxy
                // answers with this page.
                state = 'starting';
            }
        }

        const drawn = JSON.stringify([state, hosts]);
        if (drawn !== lastDrawn) {
            lastDrawn = drawn;
            draw();
        }
    }

    async function copyUrl(button, url) {
        let text = 'Copied';
        try { await navigator.clipboard.writeText(url); } catch { text = 'Not copied'; }
        const label = button.querySelector('span');
        label.textContent = text;
        button.classList.add('done');
        byId('announce').textContent = `${text}: ${url}`;
        setTimeout(() => {
            label.textContent = 'Copy';
            button.classList.remove('done');
        }, 1400);
    }

    // ---- Settings

    function setView(name) {
        view = name === 'list' ? 'list' : 'cards';
        root.dataset.view = view;
        document.querySelectorAll('[data-set-view]').forEach(button =>
            button.setAttribute('aria-pressed', button.dataset.setView === view));
        draw();
    }

    function setTheme(name) {
        root.dataset.theme = name;
        document.querySelectorAll('[data-set-theme]').forEach(button =>
            button.setAttribute('aria-pressed', button.dataset.setTheme === name));
        storage.set(THEME_KEY, name === 'system' ? null : name);
    }

    function setQuery(text) {
        query = text.trim();
        current = null;
        draw();
        byId('announce').textContent = query ? `${countText(visibleLinks().length)} found` : '';
    }

    function clearSearch() {
        search.value = '';
        setQuery('');
        search.focus();
    }

    // ---- Keyboard

    const linkOf = row => row.querySelector('.link');
    const groupOf = node => node.closest('.group').dataset.group;
    const headingOf = group => [...document.querySelectorAll('.group')]
        .find(section => section.dataset.group === group)?.querySelector('.heading');
    const visibleLinks = () => [...groupsElement.querySelectorAll('.rows:not([hidden]) .link')];
    // The stops of the arrow keys, see keyAction() in hosts.js.
    const stops = () => [...groupsElement.querySelectorAll('.heading[aria-expanded=false], .rows:not([hidden]) .link')];

    // Marks one row (null: none). While the user types, the focus stays in the
    // search field and this mark shows what Enter opens.
    function mark(host) {
        current = host;
        groupsElement.querySelectorAll('.row').forEach(row =>
            row.classList.toggle('current', linkOf(row).dataset.host === host));
        if (host && document.activeElement === search) {
            search.setAttribute('aria-activedescendant', `host-${host}`);
        } else {
            search.removeAttribute('aria-activedescendant');
        }
    }

    function focusStop(stop) {
        if (!stop) return;
        stop.focus();
        stop.scrollIntoView({ block: 'nearest' });
    }

    function onKeydown(event) {
        const active = document.activeElement;
        const inSearch = active === search;
        const newTab = event.key === 'Enter' && (event.ctrlKey || event.metaKey);
        if (event.altKey || help.open || event.isComposing) return;
        if ((event.ctrlKey || event.metaKey) && !newTab) return;

        const all = stops();
        const row = active.closest('.row');
        const index = all.indexOf(row ? linkOf(row) : active);
        const boxes = () => all.map(stop => stop.getBoundingClientRect());
        const inList = view === 'list' && index >= 0;
        const action = keyAction(event.key, {
            inSearch, searching: query !== '', view, index, count: all.length,
            onHeading: active.classList.contains('heading'),
            beside: inList ? listNeighbours(boxes().map((box, i) => ({ group: groupOf(all[i]), box })), index) : null,
        });
        if (!action) return;
        event.preventDefault();

        switch (action.type) {
            case 'focus': focusStop(all[action.index]); break;
            case 'beside': focusStop(all[besideIndex(boxes(), index, action.by)]); break;
            case 'search': search.focus(); search.select(); break;
            case 'clear': clearSearch(); break;
            case 'select': {
                const links = visibleLinks();
                const next = links[links.findIndex(link => link.dataset.host === current) + action.by];
                if (next) {
                    mark(next.dataset.host);
                    next.scrollIntoView({ block: 'nearest' });
                }
                break;
            }
            case 'open': {
                const link = current && byId(`host-${current}`);
                if (link && newTab) window.open(link.href, '_blank', 'noopener');
                else if (link) link.click();
                break;
            }
            case 'expand': {
                const group = groupOf(active);
                setOpen([group], true);
                focusStop(headingOf(group).closest('.group').querySelector('.link'));
                break;
            }
            case 'collapse': {
                const group = groupOf(active);
                setOpen([group], false);
                focusStop(headingOf(group));
                break;
            }
        }
    }

    // ---- Start

    search.addEventListener('input', () => setQuery(search.value));
    search.addEventListener('focus', () => mark(query ? current || visibleLinks()[0]?.dataset.host || null : null));
    groupsElement.addEventListener('focusin', event => {
        const row = event.target.closest('.row');
        mark(row ? linkOf(row).dataset.host : null);
    });
    groupsElement.addEventListener('focusout', event => { if (!event.relatedTarget && !query) mark(null); });
    document.addEventListener('keydown', onKeydown);

    byId('clear-search').addEventListener('click', clearSearch);
    byId('toggle-all').addEventListener('click', () => {
        const open = groupsElement.querySelector('.heading[aria-expanded=false]') !== null;
        setOpen([...groupsElement.children].map(section => section.dataset.group), open);
    });
    byId('refresh').addEventListener('click', () => {
        autoRefresh = !autoRefresh;
        if (autoRefresh) refresh();
        draw();
    });
    document.querySelectorAll('[data-set-theme]').forEach(button =>
        button.addEventListener('click', () => setTheme(button.dataset.setTheme)));
    document.querySelectorAll('[data-set-view]').forEach(button =>
        button.addEventListener('click', () => {
            setView(button.dataset.setView);
            storage.set(VIEW_KEY, view);
        }));

    ['help-button', 'no-hosts-help'].forEach(id => byId(id).addEventListener('click', () => help.showModal()));
    byId('help-close').addEventListener('click', () => help.close());
    // A click on the backdrop has the dialog itself as its target.
    help.addEventListener('click', event => { if (event.target === help) help.close(); });

    if (/Mac/.test(navigator.platform)) byId('new-tab-key').textContent = 'Cmd';
    setTheme(['light', 'dark'].includes(storage.get(THEME_KEY)) ? storage.get(THEME_KEY) : 'system');
    setView(view);
    refresh();
    setInterval(() => { if (autoRefresh) refresh(); }, REFRESH_INTERVAL);
})();
