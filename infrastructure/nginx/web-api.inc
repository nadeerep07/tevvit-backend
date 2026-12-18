# Same-origin API on each web host, with the same limits as api.tevvit.com.
location = /api/v1/auth/login           { limit_req zone=auth burst=10 nodelay; proxy_pass http://tevvit_api; include /etc/nginx/conf.d/proxy.inc; }
location = /api/v1/auth/forgot-password { limit_req zone=auth burst=5 nodelay;  proxy_pass http://tevvit_api; include /etc/nginx/conf.d/proxy.inc; }
location = /api/v1/auth/reset-password  { limit_req zone=auth burst=5 nodelay;  proxy_pass http://tevvit_api; include /etc/nginx/conf.d/proxy.inc; }
location ^~ /api/v1/auth/mfa/           { limit_req zone=auth burst=10 nodelay; proxy_pass http://tevvit_api; include /etc/nginx/conf.d/proxy.inc; }
location /api/v1/public/                { limit_req zone=public burst=30 nodelay; proxy_pass http://tevvit_api; include /etc/nginx/conf.d/proxy.inc; }
location /api/ {
    limit_req zone=api burst=40 nodelay;
    proxy_pass http://tevvit_api;
    include /etc/nginx/conf.d/proxy.inc;
}
