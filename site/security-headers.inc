# Included in every location of nginx.conf: nginx drops a server-level add_header
# in any location that sets its own, so the headers are repeated through this file.
# No Content-Security-Policy: VitePress puts a small inline script in every page's
# head (it applies the saved light or dark mode before the first paint).
add_header X-Content-Type-Options "nosniff" always;
add_header X-Frame-Options "DENY" always;
add_header Referrer-Policy "strict-origin-when-cross-origin" always;
add_header Permissions-Policy "camera=(), microphone=(), geolocation=()" always;
