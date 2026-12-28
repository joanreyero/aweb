"""Two tries of one mail under one message ID, each signed anew, make one message.

A client that sends again signs again: the message ID and the words are the
same, and the timestamp (and a new thread's conversation ID) are not. So the
service sees two different signed messages under one ID.
"""

import asyncio
import json
from datetime import datetime, timedelta
from uuid import uuid4

import pytest
from httpx import ASGITransport, AsyncClient

from awid.signing import canonical_json_bytes, sign_message
from test_mail_send_retry import (
    _both_past_the_lookup,
    _counts,
    _sender,
    _signed_send,
)


def _signed_again(alice_sk, request, *, conversation_id=None):
    """The same mail as a later try of the client signs it."""
    claims = json.loads(request["signed_payload"])
    later = datetime.fromisoformat(claims["timestamp"]) + timedelta(seconds=1)
    claims["timestamp"] = later.isoformat().replace("+00:00", "Z")
    again = {**request, "timestamp": claims["timestamp"]}
    if conversation_id is not None:
        claims["conversation_id"] = again["conversation_id"] = conversation_id
    signed = canonical_json_bytes(claims)
    again["signed_payload"] = signed.decode()
    again["signature"] = sign_message(alice_sk, signed)
    return again


async def _two_tries(aweb_cloud_db, *, new_thread):
    db, app, events, alice_sk, alice_key, bob_key = await _sender(aweb_cloud_db)
    conversation_id = str(uuid4())
    client = AsyncClient(
        transport=ASGITransport(app=app, raise_app_exceptions=False),
        base_url="http://test",
    )
    if not new_thread:
        opening = _signed_send(
            alice_sk,
            alice_key,
            bob_key,
            conversation_id=conversation_id,
            body="opening",
        )
        assert (await client.post("/v1/messages", json=opening)).status_code == 200
        events.clear()
    first = _signed_send(
        alice_sk, alice_key, bob_key, conversation_id=conversation_id, body="twice"
    )
    second = _signed_again(
        alice_sk, first, conversation_id=str(uuid4()) if new_thread else None
    )
    assert first["message_id"] == second["message_id"]
    assert first["signed_payload"] != second["signed_payload"]
    return db, client, events, first, second


@pytest.mark.asyncio
@pytest.mark.parametrize("new_thread", [True, False])
async def test_two_tries_that_race_store_one_message(
    aweb_cloud_db, monkeypatch, new_thread
):
    db, client, events, first, second = await _two_tries(
        aweb_cloud_db, new_thread=new_thread
    )
    before = await _counts(db)
    _both_past_the_lookup(monkeypatch)
    answers = await asyncio.gather(
        client.post("/v1/messages", json=first),
        client.post("/v1/messages", json=second),
    )
    stored = 0 if answers[0].status_code == 200 else 1
    lost = 1 - stored
    assert answers[stored].status_code == 200, answers[stored].text
    # The try that lost finds the other one's row only when it writes its own.
    # The service answers that with a 500 today, and a 409, as to a later try,
    # is right too. Either way the sender can ask what became of its message:
    # the read by the ID gives the try that was stored, and the lost one sent
    # again is refused as a taken ID.
    assert answers[lost].status_code in (409, 500), answers[lost].text
    read = await client.get(f"/v1/messages/{first['message_id']}")
    again = await client.post("/v1/messages", json=(first, second)[lost])
    await client.aclose()
    assert read.status_code == 200, read.text
    assert read.json()["signed_payload"] == (first, second)[stored]["signed_payload"]
    assert again.status_code == 409, again.text
    messages, conversations = await _counts(db)
    assert messages == before[0] + 1
    assert conversations == 1
    assert events == [("message.sent", first["message_id"])]


@pytest.mark.asyncio
@pytest.mark.parametrize("new_thread", [True, False])
async def test_a_later_try_is_refused_as_a_taken_id(aweb_cloud_db, new_thread):
    db, client, events, first, second = await _two_tries(
        aweb_cloud_db, new_thread=new_thread
    )
    stored = await client.post("/v1/messages", json=first)
    assert stored.status_code == 200, stored.text
    after_first = await _counts(db)
    again = await client.post("/v1/messages", json=second)
    read = await client.get(f"/v1/messages/{first['message_id']}")
    await client.aclose()
    assert again.status_code == 409, again.text
    assert again.json()["detail"].startswith(
        "message_id already exists for a different signed message"
    )
    assert read.status_code == 200, read.text
    assert read.json()["signed_payload"] == first["signed_payload"]
    assert await _counts(db) == after_first
    assert events == [("message.sent", first["message_id"])]
