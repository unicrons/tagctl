FROM node:22-bookworm-slim@sha256:c88745c2d38bc82ba20d2bdfdb18423b1d2b8968dbcfc6dbae140044ed14b31e

ENV PUPPETEER_SKIP_DOWNLOAD=true

RUN npm install --global mint@4.2.313

WORKDIR /docs

EXPOSE 3000

CMD ["mint", "dev", "--no-open"]
