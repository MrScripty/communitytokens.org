// Security and Privacy FAQ page: load site settings so the header Donate link and footer line
// follow the gateway's donate_url setting.
"use strict";

CT.siteInfo();
// The gateway names the script that counts visits in its pages only while it counts (ADR 0087).
CT.show("visits-now", document.querySelector('script[src="/_/visits.js"]') !== null);
