## Why

The api takes both session lengths as settings, and neither the Helm chart nor the Compose files pass them on. Someone who sets them in `.env` gets no effect and no warning.

## What Changes

- An install from the chart or the Compose files can set both lengths.
