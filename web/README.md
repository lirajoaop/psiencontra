# PsiEncontra web

Next.js frontend (App Router, Tailwind CSS 4). Project overview, environment variables and deployment are in the [root README](../README.md).

```bash
npm install
npm run dev     # http://localhost:3000
npm run lint
npm run build
```

| Variable | Default | Use |
|---|---|---|
| `NEXT_PUBLIC_API_URL` | `http://localhost:8080/api/v1` | API base URL |
| `NEXT_PUBLIC_SITE_URL` | Derived from the deployment | Share links, Story QR code and page metadata |
