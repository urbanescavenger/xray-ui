'use strict';

// rpcd ucode object for the LuCI wrapper. File name xray-ui.uc exposes the
// ubus object name "xray-ui"; the methods are whitelisted in the acl.d file.

const fs = require('fs');
const uci = require('uci');

const PROG = '/usr/lib/xray-ui/xray-ui';
const INIT = '/etc/init.d/xray-ui';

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
		}
	}
};
