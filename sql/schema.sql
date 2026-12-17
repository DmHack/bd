-- Документная модель. Сеть хранится целиком как JSONB-документ в отдельной схеме netcap2,
-- абоненты сети ссылаются на public.cust по cust_id (проверяется триггером).
CREATE SCHEMA IF NOT EXISTS netcap2;

CREATE TABLE IF NOT EXISTS netcap2.network (
    id          serial PRIMARY KEY,
    name        text NOT NULL,
    doc         jsonb NOT NULL,            -- {nodes:[], links:[], subscribers:[], meta:{}}
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS netcap2.result (
    id           serial PRIMARY KEY,
    network_id   integer NOT NULL REFERENCES netcap2.network(id) ON DELETE CASCADE,
    computed_at  timestamptz NOT NULL DEFAULT now(),
    mode         text NOT NULL,            -- equal | weighted
    status       text NOT NULL,
    optimistic   numeric,
    realistic    numeric,
    total_flow   numeric,
    elapsed_ms   integer,
    payload      jsonb NOT NULL
);

-- Триггер: все cust_id абонентов документа должны существовать в public.cust
CREATE OR REPLACE FUNCTION netcap2.check_subscribers() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE bad integer;
BEGIN
    SELECT (s->>'cust_id')::int INTO bad
      FROM jsonb_array_elements(COALESCE(NEW.doc->'subscribers', '[]'::jsonb)) s
     WHERE NOT EXISTS (SELECT 1 FROM public.cust c WHERE c.cust_id = (s->>'cust_id')::int)
     LIMIT 1;
    IF bad IS NOT NULL THEN
        RAISE EXCEPTION 'Абонент cust_id=% отсутствует в таблице cust', bad;
    END IF;
    NEW.updated_at := now();
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS network_check ON netcap2.network;
CREATE TRIGGER network_check BEFORE INSERT OR UPDATE ON netcap2.network
    FOR EACH ROW EXECUTE FUNCTION netcap2.check_subscribers();

-- Полоса по тарифу (веса для взвешенной реалистической оценки)
CREATE TABLE IF NOT EXISTS netcap2.tariff_profile (
    tariff        varchar(255) PRIMARY KEY REFERENCES public.tariffs(tariff),
    guaranteed    numeric NOT NULL,   -- договорный минимум, Мбит/с
    requested     numeric NOT NULL,   -- запрос, Мбит/с
    weight        numeric NOT NULL    -- вес в справедливом распределении
);
INSERT INTO netcap2.tariff_profile VALUES ('Mini', 5, 50, 1), ('Middle', 20, 200, 2), ('Maxi', 50, 500, 4)
ON CONFLICT DO NOTHING;

-- Представление: абоненты всех сетей с данными cust
CREATE OR REPLACE VIEW netcap2.v_subscribers AS
SELECT n.id AS network_id, (s->>'id')::int AS sub_id, (s->>'node')::int AS node_id,
       c.cust_id, c.cname, c.tariff, c.origin,
       (s->>'guaranteed')::numeric AS guaranteed, (s->>'requested')::numeric AS requested
  FROM netcap2.network n
  CROSS JOIN LATERAL jsonb_array_elements(n.doc->'subscribers') s
  JOIN public.cust c ON c.cust_id = (s->>'cust_id')::int;
