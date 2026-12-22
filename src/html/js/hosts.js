// The rules of the vhost page: groups, icons, search, colours and keys. No DOM
// here (that is page.js). A classic script: its functions are globals.
// Unit tests: tests/unit/vhost_page_test.js.
//
// A host is an entry of /vhosts.json: { name, url, project?, service? }.
// project and service are the Compose labels of its container. They are
// free text: put them into the page only as text, never as HTML.

const SERVICE_ICONS = {
    'icon-api': ['api'],
    'icon-fe': ['fe', 'frontend', 'front', 'web', 'www', 'vite'],
    'icon-cdn': ['cdn'],
    'icon-docs': ['docs'],
    'icon-admin': ['admin', 'is'],
    'icon-mailpit': ['mailpit', 'mailhog', 'mailtrap', 'smtp', 'mail'],
    'icon-npm': ['npm', 'node'],
    'icon-rabbitmq': ['rabbitmq', 'rabbit', 'rmq'],
    'icon-kafka': ['kadeck', 'kafka'],
    'icon-db': ['adminer', 'db', 'database', 'pgadmin', 'pg', 'mysql', 'mariadb', 'mysqladmin', 'dbadmin'],
};

// The icon class of a host. The first of these names that has an icon wins:
// the first label of the host name ("api" of api.app.localhost), the Compose
// service, the first word of the label ("api" of api-app.example.com), the
// first word of the service ("admin" of admin-js). Only first words count: a
// later word is often the project name ("docling-api" in the project "api").
function getServiceIconClass(host) {
    const label = host.name.split('.')[0].toLowerCase();
    const service = (host.service || '').toLowerCase();
    const firstWord = name => name.split(/[-_]/)[0];

    for (const name of [label, service, firstWord(label), firstWord(service)]) {
        for (const [iconClass, names] of Object.entries(SERVICE_ICONS)) {
            if (names.includes(name)) return iconClass;
        }
    }
    return 'icon-default';
}

// Extract base domain from hostname
function getBaseDomain(hostname) {
    const parts = hostname.split('.');
    if (parts.length <= 2) return hostname;
    // Get the last two parts (TLD and domain)
    return parts.slice(-2).join('.');
}

// Group hosts by Compose project; a host without a project by base domain.
// Returns { group name: [hosts] }, without a prototype: a project can be
// named "constructor".
function groupHosts(hosts) {
    const groups = Object.create(null);

    hosts.forEach(host => {
        const group = host.project || getBaseDomain(new URL(host.url).hostname);
        (groups[group] ||= []).push(host);
    });

    return groups;
}

// The name of the service in a row.
function serviceName(host) {
    return host.service || host.name.split('.')[0];
}

// The host name in two parts: the start, and the rest that all hosts of the
// project share ("-<project>" and the domain).
function splitHostName(host) {
    const label = host.name.split('.')[0];
    const suffix = `-${host.project}`;
    const start = host.project && label.endsWith(suffix) ? label.slice(0, -suffix.length) : label;
    return [start, host.name.slice(start.length)];
}

function searchWords(query) {
    return query.toLowerCase().split(/\s+/).filter(Boolean);
}

// True when the project, the service or the host name has each word of the query.
function matchesSearch(host, query) {
    const text = [host.project || '', serviceName(host), host.name].join(' ').toLowerCase();
    return searchWords(query).every(word => text.includes(word));
}

// Splits a text at the words of the query: [{ text, hit }].
function markParts(text, query) {
    const words = searchWords(query).map(word => word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
    if (!words.length) return [{ text, hit: false }];
    // split() with a capture group: every second part is a found word.
    return text.split(new RegExp(`(${words.join('|')})`, 'i'))
        .map((part, i) => ({ text: part, hit: i % 2 === 1 }))
        .filter(part => part.text);
}

// The hue of each group: { name: hue }. It comes from the name, so a project
// normally keeps its colour. Two names with the same hue: the later one, by
// name, takes the next free hue. More than eight groups share hues.
const HUES = [255, 25, 150, 310, 75, 200, 345, 115];
function groupHues(names) {
    const hues = Object.create(null);
    const used = new Set();
    [...names].sort().forEach(name => {
        let i = [...name].reduce((sum, char) => (sum * 31 + char.codePointAt(0)) >>> 0, 7) % HUES.length;
        while (used.has(i) && used.size < HUES.length) i = (i + 1) % HUES.length;
        used.add(i);
        hues[name] = HUES[i];
    });
    return hues;
}

// What a key does. The arrow keys move between "stops": the visible rows and
// the headings of closed groups. The place:
//   inSearch   the focus is in the search field
//   searching  the search field has a query (then all groups are open)
//   view       'cards' or 'list'
//   index      the stop with the focus, or -1; count: the number of stops
//   onHeading  the stop is a heading
//   beside     only for left and right in the list: see listNeighbours()
// Returns null (leave the key to the browser) or an action: focus {index},
// search, clear, open, select {by}, beside {by}, expand, collapse.
function keyAction(key, { inSearch, searching, view, index, count, onHeading, beside }) {
    if (inSearch && searching) {
        switch (key) {
            case 'ArrowDown': return { type: 'select', by: 1 };
            case 'ArrowUp': return { type: 'select', by: -1 };
            case 'Enter': return { type: 'open' };
            case 'Escape': return { type: 'clear' };
            default: return null;
        }
    }
    if (inSearch) return key === 'ArrowDown' && count ? { type: 'focus', index: 0 } : null;
    if (key === '/') return { type: 'search' };
    if (key === 'ArrowDown' && count) return { type: 'focus', index: Math.min(index + 1, count - 1) };
    if (index < 0) return null;

    switch (key) {
        case 'ArrowUp': return index ? { type: 'focus', index: index - 1 } : { type: 'search' };
        case 'Escape': return { type: 'search' };
        case 'Home': return { type: 'focus', index: 0 };
        case 'End': return { type: 'focus', index: count - 1 };
        case 'ArrowLeft':
        case 'ArrowRight': {
            const right = key === 'ArrowRight';
            if (view === 'cards') return { type: 'beside', by: right ? 1 : -1 };
            // The list: through the columns of the project first. After the last
            // column comes the next project, before the first one the project closes.
            if (right && onHeading) return { type: 'expand' };
            const column = right ? beside.right : beside.left;
            if (column >= 0) return { type: 'focus', index: column };
            if (right) return beside.next >= 0 ? { type: 'focus', index: beside.next } : null;
            return onHeading || searching ? null : { type: 'collapse' };
        }
        default: return null;
    }
}

// The index of the box in the next column to the right (by 1) or to the left
// (by -1), at the nearest height; the same index when there is no such column.
// Boxes are like getBoundingClientRect(): { left, top, bottom }.
function besideIndex(boxes, index, by) {
    const SAME_COLUMN = 40; // px: headings and rows of a column differ a little
    const from = boxes[index];
    const middle = box => (box.top + box.bottom) / 2;
    const away = box => (box.left - from.left) * by;
    const others = boxes.filter(box => away(box) > SAME_COLUMN);
    if (!others.length) return index;

    const column = Math.min(...others.map(away));
    const nearest = others.filter(box => away(box) < column + SAME_COLUMN)
        .reduce((a, b) => Math.abs(middle(b) - middle(from)) < Math.abs(middle(a) - middle(from)) ? b : a);
    return boxes.indexOf(nearest);
}

// The stops around a stop of the list; -1 when there is none:
//   left, right  the row in the column beside, in the same project
//   next         the first stop of the next project
// Stops are { group, box }, in the order of the page.
function listNeighbours(stops, index) {
    const group = stops[index].group;
    const first = stops.findIndex(stop => stop.group === group);
    const boxes = stops.filter(stop => stop.group === group).map(stop => stop.box);
    const beside = by => {
        const found = besideIndex(boxes, index - first, by) + first;
        return found === index ? -1 : found;
    };
    return {
        left: beside(-1),
        right: beside(1),
        next: stops.findIndex((stop, i) => i > index && stop.group !== group),
    };
}
