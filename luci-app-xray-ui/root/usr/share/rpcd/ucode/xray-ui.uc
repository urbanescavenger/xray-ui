'use strict';

// rpcd ucode object for the LuCI wrapper. File name xray-ui.uc exposes the
// ubus object name "xray-ui"; the methods are whitelisted in the acl.d file.

const fs = require('fs');
const uci = require('uci');

const PROG = '/usr/lib/xray-ui/xray-ui';
const INIT = '/etc/init.d/xray-ui';
const UPDATER = '/usr/lib/xray-ui/app-update.sh';
const UPDATE_STATUS = '/tmp/xray-ui-update.status';
const UPDATE_LOCK = '/tmp/xray-ui-update.lock';

function shquote(value) {
	return "'" + replace('' + value, "'", "'\\''") + "'";
}

function command_output(cmd) {
	let pipe = fs.popen(cmd, 'r');
	let out = '';

	if (pipe) {
		out = pipe.read('all') || '';
		pipe.close();
	}

	return out;
}

function read_file(path) {
	if (!fs.access(path, 'f'))
		return '';

	let fd = fs.open(path, 'r');
	let data = '';

	if (fd) {
		data = fd.read('all') || '';
		fd.close();
	}

	return trim(data);
}

function parse_kv(text) {
	let out = {};
	let lines = split(replace('' + (text || ''), /\r/g, ''), '\n');

	for (let i = 0; i < length(lines); i++) {
		let line = lines[i];
		if (line == '')
			continue;
		let pos = index(line, '=');
		if (pos <= 0)
			continue;
		out[substr(line, 0, pos)] = substr(line, pos + 1);
	}

	return out;
}

function updater_running() {
	let pid = int(trim(read_file(UPDATE_LOCK)));

	if (pid <= 0)
		return false;

	if (system('kill -0 ' + pid + ' >/dev/null 2>&1') != 0)
		return false;

	// A stale lock whose PID was reused by the panel would otherwise report
	// "updating" forever. When pgrep is available, also require an actual
	// xray-ui update process.
	if (system('command -v pgrep >/dev/null 2>&1') == 0)
		return system('pgrep -f "[x]ray-ui update" >/dev/null 2>&1') == 0;

	return true;
}

function update_status_data() {
	let kv = parse_kv(read_file(UPDATE_STATUS));
	let current = trim(command_output(shquote(PROG) + ' -v 2>/dev/null'));
	let updating = updater_running();
	let state = updating ? 'updating' : (kv.state || 'idle');

	// An updater that died mid-update leaves state=updating in the status
	// file. Do not report "updating" forever when the lock is gone.
	if (!updating && state == 'updating')
		state = 'error';

	return {
		ok: true,
		current_version: current,
		latest: kv.latest || '',
		state: state,
		updating: updating,
		message: kv.message || ''
	};
}

function update_check_data() {
	let kv = parse_kv(command_output(shquote(UPDATER) + ' check 2>/dev/null'));

	if (kv.error)
		return { ok: false, error: kv.error };

	return {
		ok: true,
		current: kv.current || '',
		latest: kv.latest || '',
		available: (kv.available == '1')
	};
}

function update_start_data() {
	if (updater_running())
		return { started: false, error: 'update already running' };

	try { fs.unlink(UPDATE_LOCK); } catch (e) {}

	let rc = system('/sbin/start-stop-daemon -S -b -x ' + shquote(UPDATER) +
		' -- update >/tmp/xray-ui-update.log 2>&1');

	if (rc != 0)
		rc = system('(nohup ' + shquote(UPDATER) +
			' update >/tmp/xray-ui-update.log 2>&1 &)');

	return { started: (rc == 0) };
}

function uci_value(section, option, fallback) {
	let cursor = uci.cursor();
	let value = null;

	try {
		value = cursor.get('xray-ui', section, option);
	}
	catch (e) {
		value = null;
	}

	if (value == null || value == '')
		return fallback;

	return value;
}

function is_running() {
	// pidof matches the process name; pgrep is a fallback for builds without it.
	// The bracket keeps pgrep from matching its own command line.
	return system('pidof xray-ui >/dev/null 2>&1 || pgrep -f "[x]ray-ui run" >/dev/null 2>&1') == 0;
}

function panel_status() {
	let cert = uci_value('main', 'cert_file', '');
	let version = trim(command_output(shquote(PROG) + ' -v 2>/dev/null'));

	return {
		running: is_running(),
		enabled: (uci_value('main', 'enabled', '0') == '1'),
		port: int(uci_value('main', 'port', '54321')),
		listen: uci_value('main', 'listen', 'auto'),
		host: read_file('/tmp/xray-ui.listen'),
		web_base_path: uci_value('main', 'web_base_path', '/'),
		scheme: (cert != '') ? 'https' : 'http',
		version: version
	};
}

function service_action(action) {
	if (action != 'start' && action != 'stop' && action != 'restart')
		return { ok: false, error: 'invalid action' };

	let rc = system(shquote(INIT) + ' ' + action + ' >/dev/null 2>&1');

	return { ok: (rc == 0), action: action };
}

return {
	'xray-ui': {
		status: {
			call: function() {
				return panel_status();
			}
		},

		start: {
			call: function() {
				return service_action('start');
			}
		},

		stop: {
			call: function() {
				return service_action('stop');
			}
		},

		restart: {
			call: function() {
				return service_action('restart');
			}
		},

		update_status: {
			call: function() {
				return update_status_data();
			}
		},

		update_check: {
			call: function() {
				return update_check_data();
			}
		},

		update_start: {
			call: function() {
				return update_start_data();
			}
		}
	}
};
