#!/usr/bin/env python3
"""Forwards a TCP port to another: forward.py LISTEN_HOST LISTEN_PORT TO_HOST TO_PORT.

A cloud session's proxy listens on the machine's loopback, which a container
can't reach. stack.sh runs this on Docker's host address in front of it, so
the executor's sandboxes fetch providers and clone sources the same way the
machine itself does. Nothing is opened to anything but this machine's own
containers.
"""
import asyncio
import sys


async def pump(reader, writer):
    try:
        while data := await reader.read(65536):
            writer.write(data)
            await writer.drain()
    except (ConnectionError, asyncio.CancelledError):
        pass
    finally:
        writer.close()


async def main(listen_host, listen_port, to_host, to_port):
    async def serve(reader, writer):
        try:
            up_reader, up_writer = await asyncio.open_connection(to_host, to_port)
        except OSError:
            writer.close()
            return
        await asyncio.gather(pump(reader, up_writer), pump(up_reader, writer))

    server = await asyncio.start_server(serve, listen_host, listen_port)
    async with server:
        await server.serve_forever()


if __name__ == "__main__":
    asyncio.run(main(sys.argv[1], int(sys.argv[2]), sys.argv[3], int(sys.argv[4])))
