--
-- PostgreSQL database dump
--

-- Dumped from database version 16.8
-- Dumped by pg_dump version 16.8




--
-- Name: log_alert_event; Type: TABLE; Schema: public; Owner: -
--

CREATE TABLE public.log_alert_event (
    id bigint NOT NULL,
    cluster_name character varying(128) NOT NULL,
    rule_id bigint NOT NULL,
    rule_name character varying(256) NOT NULL,
    severity character varying(32) NOT NULL,
    pod_name character varying(256),
    pod_uid character varying(128),
    namespace character varying(256),
    match_count integer DEFAULT 0 NOT NULL,
    message text,
    fired_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT now()
);


--
-- Name: log_alert_event_id_seq; Type: SEQUENCE; Schema: public; Owner: -
--

CREATE SEQUENCE public.log_alert_event_id_seq
    START WITH 1
    INCREMENT BY 1
    NO MINVALUE
    NO MAXVALUE
    CACHE 1;


--
-- Name: log_alert_event_id_seq; Type: SEQUENCE OWNED BY; Schema: public; Owner: -
--

ALTER SEQUENCE public.log_alert_event_id_seq OWNED BY public.log_alert_event.id;


--
-- Name: log_alert_event id; Type: DEFAULT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.log_alert_event ALTER COLUMN id SET DEFAULT nextval('public.log_alert_event_id_seq'::regclass);


--
-- Name: log_alert_event log_alert_event_pkey; Type: CONSTRAINT; Schema: public; Owner: -
--

ALTER TABLE ONLY public.log_alert_event
    ADD CONSTRAINT log_alert_event_pkey PRIMARY KEY (id);


--
-- Name: idx_log_alert_event_cluster; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_log_alert_event_cluster ON public.log_alert_event USING btree (cluster_name, fired_at DESC);


--
-- Name: idx_log_alert_event_rule; Type: INDEX; Schema: public; Owner: -
--

CREATE INDEX idx_log_alert_event_rule ON public.log_alert_event USING btree (rule_id, fired_at DESC);


--
-- PostgreSQL database dump complete
--

