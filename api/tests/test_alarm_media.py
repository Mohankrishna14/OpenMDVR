"""GET /alarms/{id}/media and .../content -- photos/video uploaded by
ADAS/DSM terminals (alarm_media, migration 0056). Written by device-server
(bypass); the API only reads, scoped by tenant through RLS."""
import uuid

import pytest

from conftest import login, auth_header

pytestmark = pytest.mark.asyncio

JPEG = b"\xff\xd8\xff\xe0" + b"\x00" * 60


async def _alarm_with_media(pool, tenant_id, device_id, *, content_type="image/jpeg", kind="picture", data=JPEG, name="00_64_6402_0_x.jpg"):
    from app import db as db_module

    async with db_module.tenant_scoped_connection(pool, tenant_id=None, bypass=True) as conn:
        alarm_id = (
            await (
                await conn.execute(
                    "SELECT insert_alarm(%s, %s, now(), 'dms_phone_call', 'warning')", (tenant_id, device_id)
                )
            ).fetchone()
        )[0]
        media_id = (
            await (
                await conn.execute(
                    """INSERT INTO alarm_media (tenant_id, device_id, alarm_id, alarm_time, kind, file_name, content_type, size_bytes, data)
                       VALUES (%s, %s, %s, now(), %s, %s, %s, %s, %s) RETURNING id""",
                    (tenant_id, device_id, alarm_id, kind, name, content_type, len(data), data),
                )
            ).fetchone()
        )[0]
    return alarm_id, media_id


async def test_list_and_fetch_picture(client, two_tenants, pool):
    a = two_tenants["a"]
    alarm_id, media_id = await _alarm_with_media(pool, a["tenant_id"], a["device_id"])
    token = await login(client, a["email"])

    resp = await client.get(f"/alarms/{alarm_id}/media", headers=auth_header(token))
    assert resp.status_code == 200
    items = resp.json()
    assert [i["id"] for i in items] == [str(media_id)]
    assert items[0]["kind"] == "picture" and items[0]["size_bytes"] == len(JPEG)

    resp = await client.get(f"/alarms/{alarm_id}/media/{media_id}/content", headers=auth_header(token))
    assert resp.status_code == 200
    assert resp.headers["content-type"] == "image/jpeg"
    assert resp.content == JPEG
    assert resp.headers["x-content-type-options"] == "nosniff"


async def test_other_tenant_cannot_see_media(client, two_tenants, pool):
    a, b = two_tenants["a"], two_tenants["b"]
    alarm_id, media_id = await _alarm_with_media(pool, a["tenant_id"], a["device_id"])
    token = await login(client, b["email"])

    resp = await client.get(f"/alarms/{alarm_id}/media", headers=auth_header(token))
    assert resp.status_code == 200 and resp.json() == []
    resp = await client.get(f"/alarms/{alarm_id}/media/{media_id}/content", headers=auth_header(token))
    assert resp.status_code == 404


async def test_non_image_is_download_only(client, two_tenants, pool):
    a = two_tenants["a"]
    alarm_id, media_id = await _alarm_with_media(
        pool, a["tenant_id"], a["device_id"], content_type="text/html", kind="other",
        data=b"<script>alert(1)</script>", name='evil"<name>.html',
    )
    token = await login(client, a["email"])
    resp = await client.get(f"/alarms/{alarm_id}/media/{media_id}/content", headers=auth_header(token))
    assert resp.status_code == 200
    assert resp.headers["content-type"] == "application/octet-stream"
    assert resp.headers["content-disposition"].startswith("attachment;")
    assert '"<' not in resp.headers["content-disposition"]


async def test_requires_auth(client):
    resp = await client.get(f"/alarms/{uuid.uuid4()}/media")
    assert resp.status_code in (401, 403)
