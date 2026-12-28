FROM node:26-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214

ENV PUPPETEER_SKIP_DOWNLOAD=true

RUN npm install --global mint@4.2.313

WORKDIR /docs

EXPOSE 3000

CMD ["mint", "dev", "--no-open"]
