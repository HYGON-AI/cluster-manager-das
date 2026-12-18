--
-- PostgreSQL database dump
--

-- Dumped from database version 16.8
-- Dumped by pg_dump version 16.8




--
-- Name: container_event; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.container_event (
    id bigint NOT NULL,
    namespace character varying(256) NOT NULL,
    pod_name character varying(256) NOT NULL,
    pod_uid character varying(128),
    container_name character varying(256),
    event_type character varying(32) NOT NULL,
    reason character varying(128),
    message text,
    first_timestamp timestamp with time zone NOT NULL,
    last_timestamp timestamp with time zone NOT NULL,
    count integer DEFAULT 1,
    source_host character varying(256),
    source_component character varying(128),
    involved_uid character varying(128),
    involved_kind character varying(64),
    involved_name character varying(256),
    created_at timestamp with time zone DEFAULT now()
);


--
-- Name: container_event_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.container_event_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: container_event_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.container_event_id_seq OWNED BY public.container_event.id;


--
-- Name: container_event id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.container_event ALTER COLUMN id SET DEFAULT nextval('public.container_event_id_seq'::regclass);


--
-- Name: container_event container_event_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.container_event
    ADD CONSTRAINT container_event_pkey PRIMARY KEY (id);


--
-- Name: idx_container_event_ns; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_container_event_ns ON public.container_event USING btree (namespace, last_timestamp DESC);


--
-- Name: idx_container_event_pod_uid; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_container_event_pod_uid ON public.container_event USING btree (pod_uid, last_timestamp DESC);


--
-- Name: idx_container_event_reason; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_container_event_reason ON public.container_event USING btree (reason, last_timestamp DESC);


--
-- PostgreSQL database dump complete
--

